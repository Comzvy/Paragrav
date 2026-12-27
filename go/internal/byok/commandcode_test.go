package byok

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuildCommandCodeLoginURL(t *testing.T) {
	u := BuildCommandCodeLoginURL("", 43210, "abc-123")
	if !strings.HasPrefix(u, "https://commandcode.ai/studio/auth/cli?") {
		t.Fatalf("unexpected login URL prefix: %s", u)
	}
	if !strings.Contains(u, "callback=http%3A%2F%2F127.0.0.1%3A43210%2Fcallback") {
		t.Fatalf("missing encoded callback URL: %s", u)
	}
	if !strings.Contains(u, "state=abc-123") || !strings.Contains(u, "mode=redirect") {
		t.Fatalf("missing state or mode=redirect: %s", u)
	}
}

func TestReadCommandCodeAuthFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "auth.json")
	content := `{"apiKey":"cc_test_123","userId":"u1","userName":"alice","keyName":"cli"}`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	creds, err := ReadCommandCodeAuthFile(path)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if creds.APIKey != "cc_test_123" || creds.UserID != "u1" || creds.UserName != "alice" {
		t.Fatalf("unexpected creds: %+v", creds)
	}
}

func TestNormalizeWireProtocolCommandCode(t *testing.T) {
	if got := NormalizeWireProtocol("", "commandcode"); got != "commandcode" {
		t.Fatalf("expected commandcode, got %q", got)
	}
	if got := NormalizeWireProtocol("commandcode", "custom"); got != "commandcode" {
		t.Fatalf("expected commandcode, got %q", got)
	}
}

func TestResolveCommandCodeGenerateURL(t *testing.T) {
	got, err := ResolveCommandCodeGenerateURL("")
	if err != nil || got != "https://api.commandcode.ai/v1/generate" {
		t.Fatalf("got %q, err %v", got, err)
	}
	got2, err := ResolveCommandCodeGenerateURL("https://api.commandcode.ai/v1/generate/")
	if err != nil || got2 != "https://api.commandcode.ai/v1/generate" {
		t.Fatalf("got %q, err %v", got2, err)
	}
}

func TestGeminiToCommandCodeRequest(t *testing.T) {
	req := map[string]any{
		"systemInstruction": map[string]any{
			"parts": []any{map[string]any{"text": "You are helpful."}},
		},
		"contents": []any{
			map[string]any{
				"role":  "user",
				"parts": []any{map[string]any{"text": "Hi"}},
			},
			map[string]any{
				"role": "model",
				"parts": []any{
					map[string]any{"thought": true, "text": "thinking..."},
					map[string]any{"functionCall": map[string]any{"id": "c1", "name": "read_file", "args": map[string]any{"path": "a.txt"}}},
				},
			},
			map[string]any{
				"role": "user",
				"parts": []any{
					map[string]any{"functionResponse": map[string]any{"id": "c1", "name": "read_file", "response": map[string]any{"content": "ok"}}},
				},
			},
		},
		"tools": []any{
			map[string]any{
				"functionDeclarations": []any{
					map[string]any{
						"name":        "read_file",
						"description": "Read a file",
						"parameters":  map[string]any{"type": "object"},
					},
				},
			},
		},
		"generationConfig": map[string]any{
			"maxOutputTokens": 4096,
			"temperature":     0.2,
		},
	}

	out := GeminiToCommandCodeRequest(req, "deepseek/deepseek-v4.1-flash", "high")
	cfg, ok := out["config"].(map[string]any)
	if !ok {
		t.Fatalf("missing config envelope: %+v", out)
	}
	for _, key := range []string{"workingDir", "date", "environment", "currentBranch", "mainBranch", "gitStatus"} {
		if _, ok := cfg[key].(string); !ok {
			t.Fatalf("config.%s must be string, got %T (%v)", key, cfg[key], cfg[key])
		}
	}
	if cfg["date"] == "" || cfg["environment"] == "" {
		t.Fatalf("config.date and config.environment must be non-empty: %+v", cfg)
	}
	if _, ok := cfg["isGitRepo"].(bool); !ok {
		t.Fatalf("config.isGitRepo must be bool, got %T", cfg["isGitRepo"])
	}
	if _, ok := cfg["structure"].([]string); !ok {
		t.Fatalf("config.structure must be []string, got %T", cfg["structure"])
	}
	if _, ok := cfg["recentCommits"].([]string); !ok {
		t.Fatalf("config.recentCommits must be []string, got %T", cfg["recentCommits"])
	}
	params, ok := out["params"].(map[string]any)
	if !ok {
		t.Fatalf("missing params envelope: %+v", out)
	}
	if params["model"] != "deepseek/deepseek-v4.1-flash" {
		t.Fatalf("unexpected model: %v", params["model"])
	}
	if params["system"] != "You are helpful." {
		t.Fatalf("unexpected system: %v", params["system"])
	}
	if params["reasoning_effort"] != "high" {
		t.Fatalf("unexpected reasoning_effort: %v", params["reasoning_effort"])
	}
	if params["max_tokens"] != 4096 {
		t.Fatalf("unexpected max_tokens: %v", params["max_tokens"])
	}
	msgs := params["messages"].([]any)
	if len(msgs) != 3 {
		t.Fatalf("expected 3 wire messages (user, assistant, tool), got %d: %+v", len(msgs), msgs)
	}
	if msgs[2].(map[string]any)["role"] != "tool" {
		t.Fatalf("expected third message role=tool, got %+v", msgs[2])
	}
}

func TestStreamAndConvertCommandCodeNDJSON(t *testing.T) {
	ndjson := strings.Join([]string{
		`{"type":"reasoning-start"}`,
		`{"type":"reasoning-delta","text":"Let me check."}`,
		`{"type":"reasoning-end"}`,
		`{"type":"text-delta","text":"Hello "}`,
		`{"type":"text-delta","text":"world"}`,
		`{"type":"tool-call","toolCallId":"tc_1","toolName":"ping","input":{"host":"1.1.1.1"}}`,
		`{"type":"finish","finishReason":"tool-calls","totalUsage":{"inputTokens":12,"outputTokens":34}}`,
	}, "\n")

	var events []map[string]any
	err := StreamCommandCodeNDJSONToCloudCode(strings.NewReader(ndjson), func(ev map[string]any) error {
		events = append(events, ev)
		return nil
	}, StreamOptions{ApproxPromptTokens: 5})
	if err != nil {
		t.Fatalf("stream error: %v", err)
	}
	if len(events) != 5 {
		t.Fatalf("expected 5 emitted events (thought + 2 text + tool + finish), got %d", len(events))
	}

	agg, convErr := ConvertCommandCodeNDJSONToCloudCode([]byte(ndjson), 5)
	if convErr != nil {
		t.Fatalf("convert error: %v", convErr)
	}
	resp := agg["response"].(map[string]any)
	um := resp["usageMetadata"].(map[string]any)
	if um["promptTokenCount"] != 12 || um["candidatesTokenCount"] != 34 {
		t.Fatalf("unexpected usageMetadata: %+v", um)
	}
	parts := resp["candidates"].([]any)[0].(map[string]any)["content"].(map[string]any)["parts"].([]any)
	if len(parts) != 3 {
		t.Fatalf("expected 3 aggregated parts (thought, merged text, tool), got %d: %+v", len(parts), parts)
	}
	if parts[1].(map[string]any)["text"] != "Hello world" {
		t.Fatalf("expected merged text 'Hello world', got %+v", parts[1])
	}

	if _, err := ConvertCommandCodeNDJSONToCloudCode([]byte(`{"type":"error","error":"insufficient credits"}`+"\n"), 0); err == nil {
		t.Fatalf("CommandCode error event must fail conversion")
	}
}

func TestGeminiToCommandCodeRequestModelRoleToolResponseAndIdPairing(t *testing.T) {
	req := map[string]any{
		"contents": []any{
			map[string]any{
				"role":  "user",
				"parts": []any{map[string]any{"text": "List projects"}},
			},
			map[string]any{
				"role": "model",
				"parts": []any{
					map[string]any{"functionCall": map[string]any{"name": "run_command", "args": map[string]any{"cmd": "ls"}}},
					map[string]any{"functionResponse": map[string]any{"name": "run_command", "response": map[string]any{"out": "Paragrav"}}},
				},
			},
		},
	}

	out := GeminiToCommandCodeRequest(req, "deepseek/deepseek-v4.1-flash", "")
	params := out["params"].(map[string]any)
	msgs := params["messages"].([]any)
	if len(msgs) != 3 {
		t.Fatalf("expected 3 messages (user, assistant, tool), got %d: %+v", len(msgs), msgs)
	}
	asstPart := msgs[1].(map[string]any)["content"].([]any)[0].(map[string]any)
	toolMsg := msgs[2].(map[string]any)
	if toolMsg["role"] != "tool" {
		t.Fatalf("expected role=tool, got %+v", toolMsg)
	}
	toolPart := toolMsg["content"].([]any)[0].(map[string]any)
	if asstPart["toolCallId"] == "" || toolPart["toolCallId"] != asstPart["toolCallId"] {
		t.Fatalf("toolCallId mismatch: assistant=%v tool=%v", asstPart["toolCallId"], toolPart["toolCallId"])
	}
}

func TestGeminiToCommandCodeRequestUpdateStepsReminder(t *testing.T) {
	makeReq := func(toolName string) map[string]any {
		req := map[string]any{
			"systemInstruction": map[string]any{
				"parts": []any{map[string]any{"text": "You are helpful."}},
			},
			"contents": []any{
				map[string]any{
					"role":  "user",
					"parts": []any{map[string]any{"text": "Plan this"}},
				},
			},
		}
		if toolName != "" {
			req["tools"] = []any{
				map[string]any{
					"functionDeclarations": []any{
						map[string]any{"name": toolName, "description": "Tool"},
					},
				},
			}
		}
		return req
	}

	outWith := GeminiToCommandCodeRequest(makeReq("update_steps"), "deepseek/deepseek-v4.1-flash", "high")
	paramsWith := outWith["params"].(map[string]any)
	sysWith := asString(paramsWith["system"])
	if !strings.Contains(sysWith, updateStepsReminderMarker) {
		t.Fatalf("expected update_steps reminder in CommandCode system prompt, got %q", sysWith)
	}

	outWithout := GeminiToCommandCodeRequest(makeReq("read_file"), "deepseek/deepseek-v4.1-flash", "high")
	paramsWithout := outWithout["params"].(map[string]any)
	sysWithout := asString(paramsWithout["system"])
	if strings.Contains(sysWithout, updateStepsReminderMarker) {
		t.Fatalf("unexpected update_steps reminder without update_steps tool, got %q", sysWithout)
	}

	outNoTools := GeminiToCommandCodeRequest(makeReq(""), "deepseek/deepseek-v4.1-flash", "high")
	paramsNoTools := outNoTools["params"].(map[string]any)
	sysNoTools := asString(paramsNoTools["system"])
	if strings.Contains(sysNoTools, updateStepsReminderMarker) {
		t.Fatalf("unexpected update_steps reminder without tools, got %q", sysNoTools)
	}
}

func TestCommandCodeWhitespaceReasoningAndSchemaNormalization(t *testing.T) {
	req := map[string]any{
		"contents": []any{
			map[string]any{
				"role":  "user",
				"parts": []any{map[string]any{"text": "Run it"}},
			},
			map[string]any{
				"role": "model",
				"parts": []any{
					map[string]any{"thought": true, "text": "   "},
					map[string]any{"text": "Done"},
				},
			},
		},
		"tools": []any{
			map[string]any{
				"functionDeclarations": []any{
					map[string]any{
						"name":        "run_command",
						"description": "Execute command",
						"parametersJsonSchema": map[string]any{
							"type": "OBJECT",
							"properties": map[string]any{
								"CommandLine": map[string]any{"type": "STRING"},
							},
						},
					},
				},
			},
		},
	}

	out := GeminiToCommandCodeRequest(req, "deepseek/deepseek-v4.1-flash", "high")
	params := out["params"].(map[string]any)
	msgs := params["messages"].([]any)
	asstContent := msgs[1].(map[string]any)["content"].([]any)
	if len(asstContent) != 1 || asstContent[0].(map[string]any)["type"] != "text" {
		t.Fatalf("expected whitespace-only historical reasoning to be stripped, got %+v", asstContent)
	}
	tools := params["tools"].([]any)
	schema := tools[0].(map[string]any)["input_schema"].(map[string]any)
	if schema["type"] != "object" {
		t.Fatalf("expected normalized schema type 'object', got %v", schema["type"])
	}
	props := schema["properties"].(map[string]any)
	cmdProp := props["CommandLine"].(map[string]any)
	if cmdProp["type"] != "string" {
		t.Fatalf("expected normalized CommandLine type 'string', got %v", cmdProp["type"])
	}

	wsOnlyNDJSON := strings.Join([]string{
		`{"type":"reasoning-start"}`,
		`{"type":"reasoning-delta","text":" "}`,
		`{"type":"reasoning-end"}`,
		`{"type":"text-delta","text":"Hi"}`,
		`{"type":"finish","finishReason":"stop"}`,
	}, "\n")
	var wsEvents []map[string]any
	if err := StreamCommandCodeNDJSONToCloudCode(strings.NewReader(wsOnlyNDJSON), func(ev map[string]any) error {
		wsEvents = append(wsEvents, ev)
		return nil
	}, StreamOptions{}); err != nil {
		t.Fatalf("stream wsOnly error: %v", err)
	}
	if len(wsEvents) != 2 {
		t.Fatalf("expected only text + finish (no whitespace thought), got %d: %+v", len(wsEvents), wsEvents)
	}

	realNDJSON := strings.Join([]string{
		`{"type":"reasoning-delta","text":"Let"}`,
		`{"type":"reasoning-delta","text":" "}`,
		`{"type":"reasoning-delta","text":"me"}`,
		`{"type":"reasoning-end"}`,
		`{"type":"finish","finishReason":"stop"}`,
	}, "\n")
	agg, convErr := ConvertCommandCodeNDJSONToCloudCode([]byte(realNDJSON), 0)
	if convErr != nil {
		t.Fatalf("convert real NDJSON: %v", convErr)
	}
	parts := agg["response"].(map[string]any)["candidates"].([]any)[0].(map[string]any)["content"].(map[string]any)["parts"].([]any)
	if len(parts) != 1 || parts[0].(map[string]any)["text"] != "Let me" {
		t.Fatalf("expected internal space in real reasoning to be preserved, got %+v", parts)
	}
}

func TestDetectRepeatedInvalidToolCallLoop(t *testing.T) {
	makeRound := func(toolName string, args map[string]any, errText string) []any {
		return []any{
			map[string]any{
				"role":  "model",
				"parts": []any{map[string]any{"functionCall": map[string]any{"id": "c1", "name": toolName, "args": args}}},
			},
			map[string]any{
				"role": "user",
				"parts": []any{map[string]any{"functionResponse": map[string]any{
					"id":       "c1",
					"name":     toolName,
					"response": map[string]any{"error": errText},
				}}},
			},
		}
	}

	var contents []any
	contents = append(contents, makeRound("run_command", map[string]any{"CommandLine": nil, "toolSummary": nil}, "invalid arguments:\n- at '/CommandLine': got null, want string")...)
	contents = append(contents, makeRound("run_command", map[string]any{"toolSummary": nil, "CommandLine": nil}, "invalid arguments:\n- at '/CommandLine': got null, want string")...)
	if info := DetectRepeatedInvalidToolCallLoop(map[string]any{"contents": contents}, 3); info != nil {
		t.Fatalf("expected no loop at 2 failures, got %+v", info)
	}
	contents = append(contents, makeRound("run_command", map[string]any{"CommandLine": nil, "toolSummary": nil}, "invalid arguments:\n- at '/CommandLine': got null, want string")...)
	info := DetectRepeatedInvalidToolCallLoop(map[string]any{"contents": contents}, 3)
	if info == nil || info.ToolName != "run_command" || info.ConsecutiveCount != 3 {
		t.Fatalf("expected loop info for run_command x3, got %+v", info)
	}

	// Fresh user request breaks the trailing streak.
	withUser := []any{
		contents[0], contents[1], contents[2], contents[3],
		map[string]any{"role": "user", "parts": []any{map[string]any{"text": "<USER_REQUEST>\nLanjutkan\n</USER_REQUEST>"}}},
		contents[4], contents[5],
	}
	if got := DetectRepeatedInvalidToolCallLoop(map[string]any{"contents": withUser}, 3); got != nil {
		t.Fatalf("expected <USER_REQUEST> to reset streak, got %+v", got)
	}

	// Different args must not trip the loop guard.
	var diffArgs []any
	diffArgs = append(diffArgs, makeRound("run_command", map[string]any{"CommandLine": "a"}, "invalid arguments: x")...)
	diffArgs = append(diffArgs, makeRound("run_command", map[string]any{"CommandLine": "b"}, "invalid arguments: x")...)
	diffArgs = append(diffArgs, makeRound("run_command", map[string]any{"CommandLine": "c"}, "invalid arguments: x")...)
	if got := DetectRepeatedInvalidToolCallLoop(map[string]any{"contents": diffArgs}, 3); got != nil {
		t.Fatalf("expected different args not to trip loop guard, got %+v", got)
	}

	// Packed single-turn model [functionCall, functionResponse] shape.
	packed := []any{
		map[string]any{"role": "model", "parts": []any{
			map[string]any{"functionCall": map[string]any{"name": "enter_plan_mode", "args": map[string]any{"reason": []any{}}}},
			map[string]any{"functionResponse": map[string]any{"name": "enter_plan_mode", "response": map[string]any{"error": "invalid arguments: got array, want string"}}},
		}},
		map[string]any{"role": "model", "parts": []any{
			map[string]any{"functionCall": map[string]any{"name": "enter_plan_mode", "args": map[string]any{"reason": []any{}}}},
			map[string]any{"functionResponse": map[string]any{"name": "enter_plan_mode", "response": map[string]any{"error": "invalid arguments: got array, want string"}}},
		}},
		map[string]any{"role": "model", "parts": []any{
			map[string]any{"functionCall": map[string]any{"name": "enter_plan_mode", "args": map[string]any{"reason": []any{}}}},
			map[string]any{"functionResponse": map[string]any{"name": "enter_plan_mode", "response": map[string]any{"error": "invalid arguments: got array, want string"}}},
		}},
	}
	if got := DetectRepeatedInvalidToolCallLoop(map[string]any{"contents": packed}, 3); got == nil || got.ToolName != "enter_plan_mode" {
		t.Fatalf("expected packed single-turn loop to trip, got %+v", got)
	}
}

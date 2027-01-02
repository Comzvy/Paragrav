package byok

import (
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newCommandCodeTLSJSONServer(t *testing.T, handler http.HandlerFunc) *httptest.Server {
	t.Helper()
	return httptest.NewTLSServer(handler)
}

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

	// Verify stopSequences, topP, toolConfig, and responseMimeType forwarding.
	req["generationConfig"] = map[string]any{
		"maxOutputTokens":  4096,
		"temperature":      0.2,
		"topP":             0.9,
		"stopSequences":    []any{"STOP_HERE"},
		"responseMimeType": "application/json",
	}
	req["toolConfig"] = map[string]any{
		"functionCallingConfig": map[string]any{"mode": "ANY", "allowedFunctionNames": []any{"read_file"}},
	}
	out2 := GeminiToCommandCodeRequest(req, "deepseek/deepseek-v4.1-flash", "high")
	p2 := out2["params"].(map[string]any)
	if p2["top_p"] != 0.9 || p2["stop"] == nil || p2["tool_choice"] == nil || p2["response_format"] == nil {
		t.Fatalf("expected top_p/stop/tool_choice/response_format forwarded, got %+v", p2)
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
	if _, hasCached := um["cachedContentTokenCount"]; hasCached {
		t.Fatalf("expected no cachedContentTokenCount when no cache reported, got %+v", um)
	}
	parts := resp["candidates"].([]any)[0].(map[string]any)["content"].(map[string]any)["parts"].([]any)
	if len(parts) != 3 {
		t.Fatalf("expected 3 aggregated parts (thought, merged text, tool), got %d: %+v", len(parts), parts)
	}
	if parts[1].(map[string]any)["text"] != "Hello world" {
		t.Fatalf("expected merged text 'Hello world', got %+v", parts[1])
	}

	// Verify CommandCode AI SDK cacheReadTokens and fallback cache fields propagate to usageMetadata.
	cacheCases := []struct {
		name      string
		totalJSON string
		wantCache int
	}{
		{"ai-sdk inputTokenDetails.cacheReadTokens", `{"inputTokens":500,"outputTokens":40,"inputTokenDetails":{"cacheReadTokens":420,"noCacheTokens":80}}`, 420},
		{"openai prompt_tokens_details.cached_tokens", `{"inputTokens":500,"outputTokens":40,"prompt_tokens_details":{"cached_tokens":310}}`, 310},
		{"anthropic cache_read_input_tokens", `{"inputTokens":500,"outputTokens":40,"cache_read_input_tokens":275}`, 275},
		{"deepseek raw prompt_cache_hit_tokens", `{"inputTokens":500,"outputTokens":40,"raw":{"prompt_cache_hit_tokens":190}}`, 190},
		{"flat cachedInputTokens", `{"inputTokens":500,"outputTokens":40,"cachedInputTokens":123}`, 123},
	}
	for _, tc := range cacheCases {
		stream := `{"type":"text-delta","text":"ok"}` + "\n" + `{"type":"finish","finishReason":"stop","totalUsage":` + tc.totalJSON + `}`
		var evs []map[string]any
		if err := StreamCommandCodeNDJSONToCloudCode(strings.NewReader(stream), func(ev map[string]any) error {
			evs = append(evs, ev)
			return nil
		}, StreamOptions{ApproxPromptTokens: 5}); err != nil {
			t.Fatalf("%s stream error: %v", tc.name, err)
		}
		finishUM := evs[len(evs)-1]["response"].(map[string]any)["usageMetadata"].(map[string]any)
		if finishUM["cachedContentTokenCount"] != tc.wantCache {
			t.Fatalf("%s stream cachedContentTokenCount = %v, want %d (um=%+v)", tc.name, finishUM["cachedContentTokenCount"], tc.wantCache, finishUM)
		}
		aggCase, err := ConvertCommandCodeNDJSONToCloudCode([]byte(stream), 5)
		if err != nil {
			t.Fatalf("%s convert error: %v", tc.name, err)
		}
		caseUM := aggCase["response"].(map[string]any)["usageMetadata"].(map[string]any)
		if caseUM["cachedContentTokenCount"] != tc.wantCache {
			t.Fatalf("%s convert cachedContentTokenCount = %v, want %d (um=%+v)", tc.name, caseUM["cachedContentTokenCount"], tc.wantCache, caseUM)
		}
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

func TestGeminiToCommandCodeRequestWorkspaceConfig(t *testing.T) {
	dir := t.TempDir()
	gitDir := filepath.Join(dir, ".git")
	if err := os.MkdirAll(filepath.Join(gitDir, "refs", "heads", "main"), 0o755); err != nil {
		t.Fatalf("mkdir git refs: %v", err)
	}
	if err := os.WriteFile(filepath.Join(gitDir, "HEAD"), []byte("ref: refs/heads/main\n"), 0o644); err != nil {
		t.Fatalf("write HEAD: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("hi\n"), 0o644); err != nil {
		t.Fatalf("write README: %v", err)
	}
	req := map[string]any{
		"systemInstruction": map[string]any{
			"parts": []any{map[string]any{"text": "Command Working Directory: " + dir + "\nActive Workspaces:\n- " + dir}},
		},
		"contents": []any{map[string]any{"role": "user", "parts": []any{map[string]any{"text": "Hi"}}}},
	}
	out := GeminiToCommandCodeRequest(req, "deepseek/deepseek-v4.1-flash", "high")
	cfg, ok := out["config"].(map[string]any)
	if !ok {
		t.Fatalf("missing config map: %+v", out)
	}
	if got := asString(cfg["workingDir"]); got != dir {
		t.Fatalf("workingDir = %q, want %q", got, dir)
	}
	if isGit, _ := cfg["isGitRepo"].(bool); !isGit {
		t.Fatalf("expected isGitRepo=true, got %+v", cfg)
	}
	if br := asString(cfg["currentBranch"]); br != "main" {
		t.Fatalf("currentBranch = %q, want main", br)
	}
	if mb := asString(cfg["mainBranch"]); mb != "main" {
		t.Fatalf("mainBranch = %q, want main", mb)
	}
	structure, _ := cfg["structure"].([]string)
	foundReadme := false
	for _, s := range structure {
		if s == "README.md" {
			foundReadme = true
		}
	}
	if !foundReadme {
		t.Fatalf("expected README.md in structure, got %v", structure)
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

func TestCommandCodeParseResetAtMs(t *testing.T) {
	now := int64(1_700_000_000_000)
	// Unix seconds
	if got := commandCodeParseResetAtMs(float64(1_700_003_600), now); got != 1_700_003_600_000 {
		t.Fatalf("unix seconds: got %d", got)
	}
	// Unix ms
	if got := commandCodeParseResetAtMs(float64(1_700_007_200_000), now); got != 1_700_007_200_000 {
		t.Fatalf("unix ms: got %d", got)
	}
	// ISO-8601 / RFC3339
	if got := commandCodeParseResetAtMs("2023-11-14T22:13:20Z", 1_699_000_000_000); got != 1_700_000_000_000 {
		t.Fatalf("iso-8601: got %d", got)
	}
	// Missing or past returns 0
	if got := commandCodeParseResetAtMs(0, now); got != 0 {
		t.Fatalf("zero: got %d", got)
	}
	if got := commandCodeParseResetAtMs(float64(1_600_000_000), now); got != 0 {
		t.Fatalf("past seconds: got %d", got)
	}
}

func TestFetchCommandCodeQuotaFull(t *testing.T) {
	origClient := commandCodeHTTPClient
	srv := newCommandCodeTLSJSONServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer cc_secret_key_123" {
			t.Errorf("unexpected auth header: %s", r.Header.Get("Authorization"))
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case CommandCodeCreditsPath:
			_, _ = w.Write([]byte(`{
				"credits": {
					"belowThreshold": true,
					"creditThreshold": 5,
					"monthlyCredits": 26.605,
					"purchasedCredits": 3.5,
					"freeCredits": 0
				},
				"windowLimits": {
					"limited": true,
					"exceeded": false,
					"fiveHour": {"used": 2.1666, "cap": 14, "exceeded": false, "resetAt": 1800003600},
					"weekly": {"used": 13.909, "cap": 35, "exceeded": false, "resetAt": 1800600000000}
				}
			}`))
		case CommandCodeSubscriptionsPath:
			_, _ = w.Write([]byte(`{"status":"active","planId":"individual-goat","currentPeriodEnd":"2027-01-16T00:00:00.000Z"}`))
		case CommandCodeUsageSummaryPath:
			if r.URL.Query().Get("orgId") != "org_42" {
				t.Errorf("expected orgId=org_42, got %q", r.URL.RawQuery)
			}
			_, _ = w.Write([]byte(`{"totalMonthlyCredits":43.384,"periodBasis":"billing-period"}`))
		default:
			http.NotFound(w, r)
		}
	})
	defer srv.Close()
	client := srv.Client()
	client.CheckRedirect = origClient.CheckRedirect
	commandCodeHTTPClient = client
	t.Cleanup(func() { commandCodeHTTPClient = origClient })

	q := FetchCommandCodeQuota(nil, srv.URL, "cc_secret_key_123", "org_42")
	if q == nil || !q.OK {
		t.Fatalf("expected ok quota, got %+v", q)
	}
	if q.PlanID != "individual-goat" || q.SubscriptionStatus != "active" || q.PeriodEnd == "" {
		t.Fatalf("unexpected subscription fields: %+v", q)
	}
	if math.Abs(q.MonthlyCredits-26.605) > 1e-4 || math.Abs(q.PurchasedCredits-3.5) > 1e-4 || q.FreeCredits != 0 {
		t.Fatalf("unexpected credits: %+v", q)
	}
	if !q.Limited || !q.BelowThreshold {
		t.Fatalf("unexpected flags: limited=%v below=%v", q.Limited, q.BelowThreshold)
	}
	if q.TotalMonthlyCredits != 43.384 {
		t.Fatalf("unexpected totalMonthlyCredits: %v", q.TotalMonthlyCredits)
	}
	if q.FiveHour == nil || q.Weekly == nil {
		t.Fatalf("expected fiveHour and weekly windows: %+v", q)
	}
	// (14 - 2.1666)/14 = 84.5% -> 85
	if q.FiveHour.UsedPercent != 15 || q.FiveHour.RemainingPercent != 85 || q.FiveHour.Exceeded {
		t.Fatalf("unexpected fiveHour: %+v", q.FiveHour)
	}
	// (35 - 13.909)/35 = 60.26% -> 60
	if q.Weekly.UsedPercent != 40 || q.Weekly.RemainingPercent != 60 || q.Weekly.Exceeded {
		t.Fatalf("unexpected weekly: %+v", q.Weekly)
	}
	if q.FiveHour.ResetAtMs != 1_800_003_600_000 || q.Weekly.ResetAtMs != 1_800_600_000_000 {
		t.Fatalf("unexpected resetAtMs: 5h=%d weekly=%d", q.FiveHour.ResetAtMs, q.Weekly.ResetAtMs)
	}
	if q.Monthly == nil {
		t.Fatalf("expected derived monthly window, got nil")
	}
	expectedCap := 43.384 + 26.605
	if math.Abs(q.Monthly.Used-43.384) > 1e-4 || math.Abs(q.Monthly.Cap-expectedCap) > 1e-3 {
		t.Fatalf("unexpected monthly used/cap: %+v", q.Monthly)
	}
	if q.Monthly.UsedPercent != 62 || q.Monthly.RemainingPercent != 38 || q.Monthly.Exceeded {
		t.Fatalf("unexpected monthly pct/exceeded: %+v", q.Monthly)
	}
	expectedPeriodMs, _ := time.Parse(time.RFC3339Nano, "2027-01-16T00:00:00.000Z")
	if q.Monthly.ResetAtMs != expectedPeriodMs.UnixMilli() {
		t.Fatalf("unexpected monthly resetAtMs: got %d want %d", q.Monthly.ResetAtMs, expectedPeriodMs.UnixMilli())
	}
	if q.Monthly.ResetRemainingMs <= 0 {
		t.Fatalf("expected positive monthly resetRemainingMs: %+v", q.Monthly)
	}
}

func TestFetchCommandCodeQuotaExceededAndPartial404(t *testing.T) {
	origClient := commandCodeHTTPClient
	srv := newCommandCodeTLSJSONServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case CommandCodeCreditsPath:
			_, _ = w.Write([]byte(`{
				"credits": {"monthlyCredits": 0, "purchasedCredits": 0, "freeCredits": 0, "belowThreshold": true},
				"windowLimits": {
					"limited": true,
					"fiveHour": {"used": 15, "cap": 14, "exceeded": true, "resetAt": 0},
					"weekly": {"used": 5, "cap": 0, "exceeded": false, "resetAt": 0}
				}
			}`))
		case CommandCodeSubscriptionsPath:
			http.NotFound(w, r)
		case CommandCodeUsageSummaryPath:
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`oops`))
		}
	})
	defer srv.Close()
	client := srv.Client()
	client.CheckRedirect = origClient.CheckRedirect
	commandCodeHTTPClient = client
	t.Cleanup(func() { commandCodeHTTPClient = origClient })

	q := FetchCommandCodeQuota(nil, srv.URL, "cc_partial_key", "")
	if q == nil || !q.OK {
		t.Fatalf("expected partial ok quota despite 404/500, got %+v", q)
	}
	if q.FiveHour == nil || q.FiveHour.UsedPercent != 100 || q.FiveHour.RemainingPercent != 0 || !q.FiveHour.Exceeded {
		t.Fatalf("expected exceeded fiveHour percent 0, got %+v", q.FiveHour)
	}
	if q.Weekly == nil || q.Weekly.UsedPercent != -1 || q.Weekly.RemainingPercent != -1 {
		t.Fatalf("expected cap==0 weekly percent -1, got %+v", q.Weekly)
	}
	if q.Monthly != nil {
		t.Fatalf("expected nil monthly when usage summary fails, got %+v", q.Monthly)
	}
}

func TestFetchCommandCodeQuotaUnauthorizedRedactsKey(t *testing.T) {
	origClient := commandCodeHTTPClient
	secret := "cc_super_secret_999"
	srv := newCommandCodeTLSJSONServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"invalid key ` + secret + `"}`))
	})
	defer srv.Close()
	client := srv.Client()
	client.CheckRedirect = origClient.CheckRedirect
	commandCodeHTTPClient = client
	t.Cleanup(func() { commandCodeHTTPClient = origClient })

	q := FetchCommandCodeQuota(nil, srv.URL, secret, "")
	if q == nil || q.OK {
		t.Fatalf("expected ok=false on 401, got %+v", q)
	}
	if strings.Contains(q.Error, secret) || !strings.Contains(q.Error, "401") {
		t.Fatalf("expected redacted HTTP 401 error, got %q", q.Error)
	}
}

func TestFetchCommandCodeQuotaMonthlyPrecedenceAndEdgeCases(t *testing.T) {
	t.Run("explicit monthly overrides derived and backfills periodEnd", func(t *testing.T) {
		origClient := commandCodeHTTPClient
		periodEnd := time.Now().UTC().Add(48 * time.Hour).Truncate(time.Second).Format(time.RFC3339Nano)
		srv := newCommandCodeTLSJSONServer(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case CommandCodeCreditsPath:
				_, _ = w.Write([]byte(`{
					"credits": {"monthlyCredits": 80, "purchasedCredits": 0, "freeCredits": 0},
					"windowLimits": {
						"limited": false,
						"fiveHour": {"used": 1, "cap": 10, "exceeded": false, "resetAt": 0},
						"weekly": {"used": 2, "cap": 20, "exceeded": false, "resetAt": 0},
						"monthly": {"used": 30, "cap": 100, "exceeded": false, "resetAt": 0}
					}
				}`))
			case CommandCodeSubscriptionsPath:
				_, _ = w.Write([]byte(`{"status":"active","planId":"individual-pro","currentPeriodEnd":"` + periodEnd + `"}`))
			case CommandCodeUsageSummaryPath:
				_, _ = w.Write([]byte(`{"totalMonthlyCredits":20}`))
			default:
				http.NotFound(w, r)
			}
		})
		defer srv.Close()
		client := srv.Client()
		client.CheckRedirect = origClient.CheckRedirect
		commandCodeHTTPClient = client
		t.Cleanup(func() { commandCodeHTTPClient = origClient })

		q := FetchCommandCodeQuota(nil, srv.URL, "cc_explicit_monthly", "")
		if q == nil || !q.OK || q.Monthly == nil {
			t.Fatalf("expected monthly window, got %+v", q)
		}
		if q.Monthly.Used != 30 || q.Monthly.Cap != 100 || q.Monthly.UsedPercent != 30 || q.Monthly.RemainingPercent != 70 || q.Monthly.Exceeded {
			t.Fatalf("unexpected explicit monthly values: %+v", q.Monthly)
		}
		expectedMs, _ := time.Parse(time.RFC3339Nano, periodEnd)
		if q.Monthly.ResetAtMs != expectedMs.UnixMilli() || q.Monthly.ResetRemainingMs <= 0 {
			t.Fatalf("expected backfilled resetAtMs=%d, got %+v", expectedMs.UnixMilli(), q.Monthly)
		}
	})

	t.Run("pay-as-you-go without rolling windows does not fabricate monthly", func(t *testing.T) {
		origClient := commandCodeHTTPClient
		srv := newCommandCodeTLSJSONServer(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case CommandCodeCreditsPath:
				_, _ = w.Write([]byte(`{"credits":{"monthlyCredits":0,"purchasedCredits":25,"freeCredits":0},"windowLimits":{"limited":false}}`))
			case CommandCodeSubscriptionsPath:
				http.NotFound(w, r)
			case CommandCodeUsageSummaryPath:
				_, _ = w.Write([]byte(`{"totalMonthlyCredits":12.5}`))
			default:
				http.NotFound(w, r)
			}
		})
		defer srv.Close()
		client := srv.Client()
		client.CheckRedirect = origClient.CheckRedirect
		commandCodeHTTPClient = client
		t.Cleanup(func() { commandCodeHTTPClient = origClient })

		q := FetchCommandCodeQuota(nil, srv.URL, "cc_payg", "")
		if q == nil || !q.OK {
			t.Fatalf("expected ok quota, got %+v", q)
		}
		if q.Monthly != nil {
			t.Fatalf("expected nil monthly for pay-as-you-go account, got %+v", q.Monthly)
		}
	})

	t.Run("exhausted subscription produces exceeded monthly window", func(t *testing.T) {
		origClient := commandCodeHTTPClient
		srv := newCommandCodeTLSJSONServer(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case CommandCodeCreditsPath:
				_, _ = w.Write([]byte(`{"credits":{"monthlyCredits":0,"purchasedCredits":0,"freeCredits":0},"windowLimits":{"limited":true,"fiveHour":{"used":5,"cap":14}}}`))
			case CommandCodeSubscriptionsPath:
				http.NotFound(w, r)
			case CommandCodeUsageSummaryPath:
				_, _ = w.Write([]byte(`{"totalMonthlyCredits":70}`))
			default:
				http.NotFound(w, r)
			}
		})
		defer srv.Close()
		client := srv.Client()
		client.CheckRedirect = origClient.CheckRedirect
		commandCodeHTTPClient = client
		t.Cleanup(func() { commandCodeHTTPClient = origClient })

		q := FetchCommandCodeQuota(nil, srv.URL, "cc_exhausted", "")
		if q == nil || !q.OK || q.Monthly == nil {
			t.Fatalf("expected monthly window for exhausted subscription, got %+v", q)
		}
		if !q.Monthly.Exceeded || q.Monthly.UsedPercent != 100 || q.Monthly.RemainingPercent != 0 {
			t.Fatalf("expected exceeded monthly 100/0, got %+v", q.Monthly)
		}
	})
}

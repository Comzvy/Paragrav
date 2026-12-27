package byok

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func startFakeProxy(t *testing.T, cfg map[string]any) (*HybridProxyServer, *StartInfo) {
	t.Helper()
	token, err := GenerateAuthToken()
	if err != nil {
		t.Fatalf("GenerateAuthToken: %v", err)
	}
	proxy, err := NewHybridProxyServer(ServerOptions{
		Host:           "127.0.0.1",
		Port:           0,
		ServiceName:    ServiceDesktop,
		InitialConfig:  cfg,
		CloudCodeHosts: []string{"https://daily-cloudcode-pa.googleapis.com"},
		AuthToken:      token,
		Logger:         &silentLogger{},
	})
	if err != nil {
		t.Fatalf("NewHybridProxyServer: %v", err)
	}
	info, err := proxy.Start()
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = proxy.Stop(250 * time.Millisecond) })
	return proxy, info
}

func byokProfile(id, provider, baseURL, proto, model, key string) map[string]any {
	return map[string]any{
		"id":           id,
		"name":         id,
		"providerId":   provider,
		"apiKey":       key,
		"baseUrl":      baseURL,
		"wireProtocol": proto,
		"enabled":      true,
		"models":       []any{map[string]any{"modelId": model, "enabled": true}},
	}
}

func TestCommandCodeNonStreamingMultilineAndErrorEvents(t *testing.T) {
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-ndjson")
		_, _ = w.Write([]byte(strings.Join([]string{
			`{"type":"text-delta","text":"Hello "}`,
			`{"type":"text-delta","text":"world"}`,
			`{"type":"finish","finishReason":"stop","totalUsage":{"inputTokens":3,"outputTokens":2}}`,
		}, "\n") + "\n"))
	}))
	defer provider.Close()

	cfg := map[string]any{
		"schemaVersion":   2,
		"enabled":         true,
		"activeProfileId": "p_cc",
		"profiles": []any{
			byokProfile("p_cc", "commandcode", provider.URL, "commandcode", "deepseek/deepseek-v4.1-flash", "cc-fake-key"),
		},
	}
	proxy, info := startFakeProxy(t, cfg)
	client := testAuthedClient(proxy)
	resp, err := client.Post(info.CloudCodeURL+"/v1internal:generateContent", "application/json", strings.NewReader(`{"model":"agy-byok::p_cc::deepseek/deepseek-v4.1-flash","request":{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}}`))
	if err != nil {
		t.Fatalf("generateContent: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("multi-line CommandCode status=%d body=%s", resp.StatusCode, body)
	}
	if !strings.Contains(string(body), "Hello world") {
		t.Fatalf("expected aggregated CommandCode text, got %s", body)
	}

	errProvider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-ndjson")
		_, _ = w.Write([]byte(`{"type":"error","error":"insufficient credits"}` + "\n"))
	}))
	defer errProvider.Close()
	cfg["profiles"] = []any{
		byokProfile("p_cc", "commandcode", errProvider.URL, "commandcode", "deepseek/deepseek-v4.1-flash", "cc-fake-key"),
	}
	proxy2, info2 := startFakeProxy(t, cfg)
	resp2, err := testAuthedClient(proxy2).Post(info2.CloudCodeURL+"/v1internal:generateContent", "application/json", strings.NewReader(`{"model":"agy-byok::p_cc::deepseek/deepseek-v4.1-flash","request":{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}}`))
	if err != nil {
		t.Fatalf("error generateContent: %v", err)
	}
	body2, _ := io.ReadAll(resp2.Body)
	_ = resp2.Body.Close()
	if resp2.StatusCode == http.StatusOK {
		t.Fatalf("CommandCode error event must not succeed, got 200 body=%s", body2)
	}
}

func TestLooseBilling400DoesNotDisableHealthyKey(t *testing.T) {
	var hits int
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if hits == 1 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"tools[0].function.description: text about billing is too long"}}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"still-ok"}}]}`))
	}))
	defer provider.Close()

	cfg := map[string]any{
		"schemaVersion":   2,
		"enabled":         true,
		"activeProfileId": "p_ok",
		"autoFailover":    true,
		"profiles": []any{
			byokProfile("p_ok", "openai", provider.URL+"/v1", "openai", "gpt-4.1", "sk-fake-healthy-key"),
		},
	}
	proxy, info := startFakeProxy(t, cfg)
	client := testAuthedClient(proxy)
	reqBody := `{"model":"agy-byok::p_ok::gpt-4.1","request":{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}}`
	resp, err := client.Post(info.CloudCodeURL+"/v1internal:generateContent", "application/json", strings.NewReader(reqBody))
	if err != nil {
		t.Fatalf("first request: %v", err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests {
		t.Fatalf("ordinary billing wording must not exhaust the key")
	}

	resp2, err := client.Post(info.CloudCodeURL+"/v1internal:generateContent", "application/json", strings.NewReader(reqBody))
	if err != nil {
		t.Fatalf("second request: %v", err)
	}
	body2, _ := io.ReadAll(resp2.Body)
	_ = resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK || !strings.Contains(string(body2), "still-ok") {
		t.Fatalf("healthy key was disabled after ordinary 400: status=%d body=%s", resp2.StatusCode, body2)
	}
}

func TestProviderErrorBodyAndTruncatedStreamAreFailures(t *testing.T) {
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		if asBool(req["stream"], false) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"partial\"}}]}\n\n"))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"error":{"message":"upstream exploded"}}`))
	}))
	defer provider.Close()

	cfg := map[string]any{
		"schemaVersion":   2,
		"enabled":         true,
		"activeProfileId": "p_fail",
		"profiles": []any{
			byokProfile("p_fail", "openai", provider.URL+"/v1", "openai", "gpt-4.1", "sk-fake-fail-key"),
		},
	}
	proxy, info := startFakeProxy(t, cfg)
	client := testAuthedClient(proxy)

	resp, err := client.Post(info.CloudCodeURL+"/v1internal:generateContent", "application/json", strings.NewReader(`{"model":"agy-byok::p_fail::gpt-4.1","request":{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}}`))
	if err != nil {
		t.Fatalf("json error body: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		t.Fatalf("HTTP 200 error body must fail, got %s", body)
	}

	streamResp, err := client.Post(info.CloudCodeURL+"/v1internal:streamGenerateContent?alt=sse", "application/json", strings.NewReader(`{"model":"agy-byok::p_fail::gpt-4.1","request":{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}}`))
	if err != nil {
		t.Fatalf("truncated stream: %v", err)
	}
	streamBody, _ := io.ReadAll(streamResp.Body)
	_ = streamResp.Body.Close()
	if streamResp.StatusCode == http.StatusOK && strings.Contains(string(streamBody), `"finishReason":"STOP"`) && !strings.Contains(string(streamBody), "error") {
		t.Fatalf("truncated stream reported success: %s", streamBody)
	}
}

func TestDeletedConfigRevokesInMemoryKeys(t *testing.T) {
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"finish_reason":"stop","message":{"content":"should-not-run"}}]}`))
	}))
	defer provider.Close()

	cfgPath := filepath.Join(t.TempDir(), "config.json")
	cfg := map[string]any{
		"schemaVersion":   2,
		"enabled":         true,
		"activeProfileId": "p_del",
		"profiles": []any{
			byokProfile("p_del", "openai", provider.URL+"/v1", "openai", "gpt-4.1", "sk-fake-delete-key"),
		},
	}
	if _, err := SaveStoredState(cfgPath, cfg, map[string]int{}); err != nil {
		t.Fatalf("SaveStoredState: %v", err)
	}
	token, err := GenerateAuthToken()
	if err != nil {
		t.Fatal(err)
	}
	proxy, err := NewHybridProxyServer(ServerOptions{
		Host:       "127.0.0.1",
		Port:       0,
		ConfigPath: cfgPath,
		AuthToken:  token,
		Logger:     &silentLogger{},
	})
	if err != nil {
		t.Fatal(err)
	}
	info, err := proxy.Start()
	if err != nil {
		t.Fatal(err)
	}
	defer proxy.Stop(250 * time.Millisecond)

	if err := os.Remove(cfgPath); err != nil {
		t.Fatal(err)
	}
	resp, err := authedClient(token).Post(info.CloudCodeURL+"/v1internal:generateContent", "application/json", strings.NewReader(`{"model":"agy-byok::p_del::gpt-4.1","request":{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}}`))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode == http.StatusOK && strings.Contains(string(body), "should-not-run") {
		t.Fatalf("deleted config still served inference: %s", body)
	}
}

func TestMJSProxyCorrectnessParity(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	mjsPath, err := filepath.Abs(filepath.Join("..", "..", "..", "app", "src", "main", "assets", "remote", "byok-proxy.mjs"))
	if err != nil {
		t.Fatal(err)
	}

	script := `
import assert from 'node:assert/strict';
import { Readable } from 'node:stream';
import { pathToFileURL } from 'node:url';
const m = await import(pathToFileURL(process.argv[2]).href);
const loose = m.classifyHttpFailure(400, '{"error":{"message":"tools[0].function.description: text about billing is too long"}}', '', 300000, Date.now(), []);
assert.equal(loose.category, 'client_error');
assert.equal(loose.shouldFailover, false);
assert.equal(loose.permanent, false);
const coded = m.classifyHttpFailure(400, '{"error":{"code":"insufficient_quota","message":"quota exceeded"}}', '', 300000, Date.now(), []);
assert.equal(coded.category, 'exhausted');
assert.equal(coded.permanent, true);
assert.ok(coded.cooldownMs >= 3600000);
const health = new m.AiProfileHealth();
const d401 = m.classifyHttpFailure(401, '{"error":{"message":"bad key"}}', '', 300000, 1000, []);
health.recordFailure('p1', d401, 1000);
assert.ok(health.getCooldownUntilMs('p1') < Number.MAX_SAFE_INTEGER);
assert.equal(health.isHardBlocked('p1', health.getCooldownUntilMs('p1')), false);
assert.equal(m.extractProviderJsonError({ error: { message: 'boom' } }), 'boom');
assert.match(m.redactSensitiveTokens('Authorization: Basic dXNlcjpwYXNz'), /\[REDACTED\]/);
await assert.rejects(
  () => m.streamOpenAiSseToCloudCode(Readable.from(['data: {"choices":[{"delta":{"content":"partial"}}]}\n\n']), async () => {}, 0),
  /ended without/,
);
console.log('MJS_CORRECTNESS_OK');
`
	// argv[1] must not be the proxy path: byok-proxy.mjs treats a matching
	// process.argv[1] as direct CLI execution and would start a server.
	cmd := exec.Command(nodeBin, "--input-type=module", "-e", script, "import-only", mjsPath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("mjs correctness script failed: %v\n%s", err, out)
	}

	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(17 * time.Second)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"slow-ok"}}]}`))
	}))
	defer provider.Close()

	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config.json")
	cfg := map[string]any{
		"schemaVersion":   2,
		"enabled":         true,
		"activeProfileId": "p_slow",
		"profiles": []any{
			byokProfile("p_slow", "openai", provider.URL+"/v1", "openai", "gpt-4.1", "sk-fake-slow-key"),
		},
	}
	if _, err := SaveStoredState(cfgPath, cfg, map[string]int{}); err != nil {
		t.Fatal(err)
	}
	token, err := GenerateAuthToken()
	if err != nil {
		t.Fatal(err)
	}
	cmdProxy := exec.Command(nodeBin, mjsPath, "--host", "127.0.0.1", "--port", "0", "--config", cfgPath, "--pid-file", filepath.Join(tmp, "proxy.pid"))
	cmdProxy.Env = append(os.Environ(), "AGY_BYOK_TOKEN="+token)
	stdout, err := cmdProxy.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmdProxy.Stderr = io.Discard
	if err := cmdProxy.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmdProxy.Process.Kill()
		_, _ = cmdProxy.Process.Wait()
	})

	scanner := bufio.NewScanner(stdout)
	deadline := time.Now().Add(8 * time.Second)
	var startLine string
	for time.Now().Before(deadline) && scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if strings.HasPrefix(line, "{") {
			startLine = line
			break
		}
	}
	if startLine == "" {
		t.Fatalf("mjs proxy did not emit startup JSON")
	}
	var start map[string]any
	if err := json.Unmarshal([]byte(startLine), &start); err != nil {
		t.Fatalf("startup JSON: %v %s", err, startLine)
	}
	cloudURL, _ := start["cloudCodeUrl"].(string)
	if cloudURL == "" {
		t.Fatalf("missing cloudCodeUrl in %s", startLine)
	}
	client := &http.Client{Timeout: 25 * time.Second}
	req, _ := http.NewRequest(http.MethodPost, cloudURL+"/v1internal:generateContent", strings.NewReader(`{"model":"agy-byok::p_slow::gpt-4.1","request":{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}}`))
	req.Header.Set("Content-Type", "application/json")
	AttachByokAuth(req, token)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("slow mjs request: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !bytes.Contains(body, []byte("slow-ok")) {
		t.Fatalf("mjs header wait should match Go 300s limit, got status=%d body=%s", resp.StatusCode, body)
	}
}

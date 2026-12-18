package catalogue

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"paragrav-desktop/internal/config"
	"paragrav-desktop/internal/contracts"
)

type recordingPublisher struct {
	mu     sync.Mutex
	events []contracts.BridgeEvent
	ch     chan contracts.BridgeEvent
}

func newRecordingPublisher() *recordingPublisher {
	return &recordingPublisher{ch: make(chan contracts.BridgeEvent, 64)}
}

func (p *recordingPublisher) Publish(ev contracts.BridgeEvent) {
	p.mu.Lock()
	p.events = append(p.events, ev)
	p.mu.Unlock()
	select {
	case p.ch <- ev:
	default:
	}
}

func (p *recordingPublisher) Subscribe() (<-chan contracts.BridgeEvent, func()) {
	return p.ch, func() {}
}

func (p *recordingPublisher) snapshot() []contracts.BridgeEvent {
	p.mu.Lock()
	defer p.mu.Unlock()
	cp := make([]contracts.BridgeEvent, len(p.events))
	copy(cp, p.events)
	return cp
}

func setupTestPaths(t *testing.T) *config.Paths {
	t.Helper()
	dir := t.TempDir()
	paths, err := config.ResolvePaths(dir)
	if err != nil {
		t.Fatalf("ResolvePaths: %v", err)
	}
	if err := paths.EnsureDirs(); err != nil {
		t.Fatalf("EnsureDirs: %v", err)
	}
	return paths
}

func TestListInstalledIsolationAndRedaction(t *testing.T) {
	paths := setupTestPaths(t)
	mgr := NewManager(paths, nil)

	// Seed a skill with YAML frontmatter.
	skillDir := filepath.Join(paths.SkillsDir, "sec-audit")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	skillMD := "---\nname: Security Auditor\ndescription: >\n  Finds OWASP\n  vulnerabilities.\ntags: [security, audit]\n---\n# Body\n"
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte(skillMD), 0o644); err != nil {
		t.Fatal(err)
	}

	// Seed a built-in skill.
	builtinDir := filepath.Join(paths.AppDataDir, "builtin", "skills", "core-helper")
	if err := os.MkdirAll(builtinDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(builtinDir, "SKILL.md"), []byte("---\nname: Core Helper\ndescription: Builtin\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Seed a local plugin with hooks and rules.
	res := mgr.InstallLocalPlugin("my-plugin", "My Plugin", "Local plugin desc")
	if !strings.Contains(res, `"ok":true`) {
		t.Fatalf("InstallLocalPlugin failed: %s", res)
	}
	if err := os.WriteFile(filepath.Join(paths.PluginsDir, "my-plugin", "hooks.json"), []byte(`{"pre":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}

	// Seed MCP config containing secrets in env, headers, args, and serverUrl.
	mcpCfg := `{
  "mcpServers": {
    "db-server": {
      "command": "npx",
      "args": [
        "-y",
        "@example/db-mcp",
        "--api-key=super-secret-flag",
        "--token",
        "super-secret-next",
        "DB_PASSWORD=top-secret-pw",
        "postgres://admin:hunter2@db.internal:5432/app"
      ],
      "env": {
        "OPENAI_API_KEY": "sk-live-never-leak-this",
        "GITHUB_TOKEN": "ghp_never_leak_token",
        "APP_SECRET": "sec_never_leak",
        "DB_PASSWORD": "pw_never_leak"
      }
    },
    "remote-server": {
      "serverUrl": "https://user:pass123@mcp.example.com/sse?api_key=leakme&mode=fast",
      "headers": {
        "Authorization": "Bearer secret-bearer-val"
      }
    }
  }
}`
	if err := os.WriteFile(paths.MCPConfigFile, []byte(mcpCfg), 0o600); err != nil {
		t.Fatal(err)
	}

	raw := mgr.ListInstalledJSON()
	// Assert NO raw secrets appear anywhere in UI output.
	for _, secret := range []string{
		"sk-live-never-leak-this",
		"ghp_never_leak_token",
		"sec_never_leak",
		"pw_never_leak",
		"super-secret-flag",
		"super-secret-next",
		"top-secret-pw",
		"hunter2",
		"pass123",
		"leakme",
		"secret-bearer-val",
	} {
		if strings.Contains(raw, secret) {
			t.Fatalf("ListInstalledJSON leaked secret %q in: %s", secret, raw)
		}
	}

	var parsed struct {
		OK            bool             `json:"ok"`
		Plugins       []string         `json:"plugins"`
		Skills        []string         `json:"skills"`
		BuiltinSkills []string         `json:"builtinSkills"`
		PluginDetails []map[string]any `json:"pluginDetails"`
		SkillDetails  []map[string]any `json:"skillDetails"`
		McpServers    []string         `json:"mcpServers"`
		McpDetails    []map[string]any `json:"mcpDetails"`
	}
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		t.Fatalf("unmarshal ListInstalledJSON: %v", err)
	}
	if !parsed.OK {
		t.Fatalf("expected ok=true")
	}
	if len(parsed.Plugins) != 1 || parsed.Plugins[0] != "my-plugin" {
		t.Fatalf("unexpected plugins: %#v", parsed.Plugins)
	}
	if len(parsed.PluginDetails) != 1 || parsed.PluginDetails[0]["hasHooks"] != true {
		t.Fatalf("expected pluginDetails with hasHooks=true, got %#v", parsed.PluginDetails)
	}
	if len(parsed.Skills) != 1 || parsed.Skills[0] != "sec-audit" {
		t.Fatalf("unexpected skills: %#v", parsed.Skills)
	}
	if len(parsed.BuiltinSkills) != 1 || parsed.BuiltinSkills[0] != "core-helper" {
		t.Fatalf("unexpected builtinSkills: %#v", parsed.BuiltinSkills)
	}
	if len(parsed.SkillDetails) != 2 {
		t.Fatalf("expected 2 skillDetails, got %d", len(parsed.SkillDetails))
	}
	if parsed.SkillDetails[0]["category"] != "Security" {
		t.Fatalf("expected Security category, got %v", parsed.SkillDetails[0]["category"])
	}
	if len(parsed.McpServers) != 2 || parsed.McpServers[0] != "db-server" || parsed.McpServers[1] != "remote-server" {
		t.Fatalf("unexpected mcpServers: %#v", parsed.McpServers)
	}

	// Verify redacted args and URLs preserve non-secret structure.
	dbDetail := parsed.McpDetails[0]
	if dbDetail["envConfiguredCount"].(float64) != 4 {
		t.Fatalf("expected envConfiguredCount=4, got %v", dbDetail["envConfiguredCount"])
	}
	if _, hasRawEnv := dbDetail["env"]; hasRawEnv {
		t.Fatalf("mcpDetail must not expose raw env object")
	}
	rawArgs, _ := dbDetail["args"].([]any)
	wantArgs := []string{
		"-y",
		"@example/db-mcp",
		"--api-key=<redacted>",
		"--token",
		"<redacted>",
		"DB_PASSWORD=<redacted>",
		"postgres://<redacted>",
	}
	if len(rawArgs) != len(wantArgs) {
		t.Fatalf("unexpected redacted args len: got %#v, want %#v", rawArgs, wantArgs)
	}
	for i, w := range wantArgs {
		if rawArgs[i] != w {
			t.Fatalf("redacted arg[%d] = %v, want %q", i, rawArgs[i], w)
		}
	}
	remoteDetail := parsed.McpDetails[1]
	if remoteDetail["serverUrl"] != "https://<redacted>@mcp.example.com/sse?api_key=<redacted>&mode=fast" {
		t.Fatalf("unexpected redacted serverUrl: %v", remoteDetail["serverUrl"])
	}

	// Verify RedactEnvMap helper as well.
	redactedEnv := RedactEnvMap(map[string]string{
		"API_KEY":      "abc",
		"ACCESS_TOKEN": "def",
		"CLIENT_SECRET": "ghi",
		"DB_PASSWORD":  "jkl",
		"LOG_LEVEL":    "info",
	})
	if redactedEnv["API_KEY"] != RedactedPlaceholder ||
		redactedEnv["ACCESS_TOKEN"] != RedactedPlaceholder ||
		redactedEnv["CLIENT_SECRET"] != RedactedPlaceholder ||
		redactedEnv["DB_PASSWORD"] != RedactedPlaceholder ||
		redactedEnv["LOG_LEVEL"] != "info" {
		t.Fatalf("unexpected RedactEnvMap output: %#v", redactedEnv)
	}
}

func TestPathTraversalProtection(t *testing.T) {
	paths := setupTestPaths(t)
	mgr := NewManager(paths, nil)

	badIDs := []string{
		"",
		".",
		"..",
		"../escape",
		"..\\escape",
		".hidden",
		"foo/bar",
		"foo\\bar",
		"a..b",
		"bad name",
		"bad\x00id",
	}
	for _, bad := range badIDs {
		if got := SanitizeID(bad); got != "" {
			t.Fatalf("SanitizeID(%q) = %q, want empty", bad, got)
		}
		if res := mgr.InstallLocalPlugin(bad, "x", "y"); !strings.Contains(res, `"ok":false`) {
			t.Fatalf("InstallLocalPlugin(%q) should fail, got %s", bad, res)
		}
		if res := mgr.RemoveLocalPlugin(bad); !strings.Contains(res, `"ok":false`) {
			t.Fatalf("RemoveLocalPlugin(%q) should fail, got %s", bad, res)
		}
		if res := mgr.UninstallItem(bad, false); !strings.Contains(res, `"ok":false`) {
			t.Fatalf("UninstallItem(%q) should fail, got %s", bad, res)
		}
	}
}

func TestMcpCrudValidationAndKeepExisting(t *testing.T) {
	paths := setupTestPaths(t)
	mgr := NewManager(paths, nil)

	// 1. Install stdio MCP server with valid Windows bare command (npx.cmd).
	installJSON := `{
		"kind": "mcp",
		"mcpAction": "install",
		"id": "github-mcp",
		"transport": "stdio",
		"command": "npx.cmd",
		"args": ["-y", "@modelcontextprotocol/server-github", "--token=ghp_initial"],
		"env": {"GITHUB_TOKEN": "ghp_secret_1", "MODE": "read"}
	}`
	resStr := mgr.InstallItemAsync(context.Background(), installJSON)
	var res map[string]any
	if err := json.Unmarshal([]byte(resStr), &res); err != nil || res["ok"] != true || res["sync"] != true {
		t.Fatalf("MCP install failed: %s", resStr)
	}
	if strings.Contains(resStr, "ghp_secret_1") || strings.Contains(resStr, "ghp_initial") {
		t.Fatalf("MCP install response leaked secrets: %s", resStr)
	}

	// 2. Update with KEEP_EXISTING sentinel + clearEnvKeys.
	updateJSON := `{
		"kind": "mcp",
		"mcpAction": "install",
		"id": "github-mcp",
		"transport": "stdio",
		"command": "npx.cmd",
		"args": ["-y", "@modelcontextprotocol/server-github", "--token=` + KeepExistingSentinel + `"],
		"env": {"GITHUB_TOKEN": "` + KeepExistingSentinel + `"},
		"clearEnvKeys": ["MODE"]
	}`
	resStr = mgr.InstallItemAsync(context.Background(), updateJSON)
	if !strings.Contains(resStr, `"ok":true`) {
		t.Fatalf("MCP update failed: %s", resStr)
	}
	rawDisk, err := os.ReadFile(paths.MCPConfigFile)
	if err != nil {
		t.Fatalf("read mcp_config.json: %v", err)
	}
	if !strings.Contains(string(rawDisk), "ghp_secret_1") || !strings.Contains(string(rawDisk), "ghp_initial") {
		t.Fatalf("KEEP_EXISTING did not preserve secrets on disk: %s", string(rawDisk))
	}
	if strings.Contains(string(rawDisk), `"MODE"`) {
		t.Fatalf("clearEnvKeys did not remove MODE: %s", string(rawDisk))
	}

	// 3. Toggle disabled=true.
	toggleRes := mgr.InstallItemAsync(context.Background(), `{"kind":"mcp","mcpAction":"toggle","id":"github-mcp","enabled":false}`)
	if !strings.Contains(toggleRes, `"disabled":true`) {
		t.Fatalf("MCP toggle failed: %s", toggleRes)
	}

	// 4. Reject shell commands & dangerous env keys on Windows.
	badRequests := []string{
		`{"kind":"mcp","id":"evil1","transport":"stdio","command":"cmd.exe","args":["/c","whoami"]}`,
		`{"kind":"mcp","id":"evil2","transport":"stdio","command":"powershell.exe","args":["-c","dir"]}`,
		`{"kind":"mcp","id":"evil3","transport":"stdio","command":"bash","args":["-c","id"]}`,
		`{"kind":"mcp","id":"evil4","transport":"stdio","command":"npx;calc.exe"}`,
		`{"kind":"mcp","id":"evil5","transport":"stdio","command":"npx","env":{"PATH":"C:\\evil"}}`,
		`{"kind":"mcp","id":"evil6","transport":"stdio","command":"npx","env":{"COMSPEC":"C:\\evil.exe"}}`,
		`{"kind":"mcp","id":"evil7","transport":"stdio","command":"npx","env":{"NODE_OPTIONS":"--require=evil"}}`,
		`{"kind":"mcp","id":"evil8","transport":"remote","serverUrl":"http://evil.example.com/mcp"}`,
		`{"kind":"mcp","id":"evil9","transport":"remote","serverUrl":"https://user:pass@example.com/mcp"}`,
		`{"kind":"mcp","id":"../bad","transport":"stdio","command":"npx"}`,
	}
	for _, req := range badRequests {
		got := mgr.InstallItemAsync(context.Background(), req)
		if !strings.Contains(got, `"ok":false`) {
			t.Fatalf("expected MCP rejection for %s, got %s", req, got)
		}
	}

	// 5. Uninstall.
	delRes := mgr.InstallItemAsync(context.Background(), `{"kind":"mcp","mcpAction":"uninstall","id":"github-mcp"}`)
	if !strings.Contains(delRes, `"ok":true`) {
		t.Fatalf("MCP uninstall failed: %s", delRes)
	}
}

func TestInstallSkillAndPluginAsyncWithEvents(t *testing.T) {
	paths := setupTestPaths(t)
	pub := newRecordingPublisher()
	mgr := NewManager(paths, pub)

	// Build an in-memory ZIP archive with a skill.
	var zipBuf bytes.Buffer
	zw := zip.NewWriter(&zipBuf)
	w, err := zw.Create("demo-repo-main/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte("---\nname: Demo Skill\ndescription: Installed from zip\ncategory: Developer Tools\n---\n# Demo\n"))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/zip")
		_, _ = w.Write(zipBuf.Bytes())
	}))
	defer srv.Close()
	parsedURL, _ := url.Parse(srv.URL)
	mgr.allowTestHost = parsedURL.Host

	itemJSON, _ := json.Marshal(map[string]any{
		"id":          "demo-skill",
		"name":        "Demo Skill",
		"description": "From test archive",
		"isPlugin":    false,
		"repoUrl":     srv.URL + "/demo.zip",
	})
	resp := mgr.InstallItemAsync(context.Background(), string(itemJSON))
	if !strings.Contains(resp, `"ok":true`) {
		t.Fatalf("InstallItemAsync failed: %s", resp)
	}

	mgr.WaitForJobs()

	// Verify SKILL.md was extracted strictly inside isolated paths.SkillsDir.
	installedMD := filepath.Join(paths.SkillsDir, "demo-skill", "SKILL.md")
	data, err := os.ReadFile(installedMD)
	if err != nil {
		t.Fatalf("expected installed SKILL.md at %s: %v", installedMD, err)
	}
	if !strings.Contains(string(data), "Demo Skill") {
		t.Fatalf("unexpected SKILL.md contents: %s", string(data))
	}

	// Verify __onAgCatalogueEvent events were published including done=true, ok=true.
	events := pub.snapshot()
	if len(events) < 2 {
		t.Fatalf("expected >= 2 catalogue events, got %d", len(events))
	}
	last := events[len(events)-1]
	if last.Callback != "__onAgCatalogueEvent" || len(last.Args) != 1 {
		t.Fatalf("unexpected last event: %#v", last)
	}
	payload, _ := last.Args[0].(map[string]any)
	if payload["done"] != true || payload["ok"] != true || payload["id"] != "demo-skill" {
		t.Fatalf("unexpected final event payload: %#v", payload)
	}

	// Verify UninstallItem removes it cleanly.
	uninst := mgr.UninstallItem("demo-skill", false)
	if !strings.Contains(uninst, `"ok":true`) {
		t.Fatalf("UninstallItem failed: %s", uninst)
	}
	if _, err := os.Stat(filepath.Join(paths.SkillsDir, "demo-skill")); !os.IsNotExist(err) {
		t.Fatalf("expected demo-skill directory to be deleted")
	}

	// Also verify local plugin scaffold + remove.
	plugResp := mgr.InstallItemAsync(context.Background(), `{"id":"local-plug","name":"Local Plug","description":"Test","isPlugin":true}`)
	if !strings.Contains(plugResp, `"ok":true`) {
		t.Fatalf("InstallItemAsync plugin failed: %s", plugResp)
	}
	mgr.WaitForJobs()
	if _, err := os.Stat(filepath.Join(paths.PluginsDir, "local-plug", "plugin.json")); err != nil {
		t.Fatalf("expected plugin.json: %v", err)
	}
	if _, err := os.Stat(filepath.Join(paths.PluginsDir, "local-plug", "rules", "AGENTS.md")); err != nil {
		t.Fatalf("expected rules/AGENTS.md: %v", err)
	}
	rmResp := mgr.RemoveLocalPlugin("local-plug")
	if !strings.Contains(rmResp, `"ok":true`) {
		t.Fatalf("RemoveLocalPlugin failed: %s", rmResp)
	}
	if _, err := os.Stat(filepath.Join(paths.PluginsDir, "local-plug")); !os.IsNotExist(err) {
		t.Fatalf("expected local-plug removed")
	}

	// Verify zip-slip protection rejects traversal entries.
	var evilZip bytes.Buffer
	ezw := zip.NewWriter(&evilZip)
	ew, _ := ezw.Create("../evil.txt")
	_, _ = ew.Write([]byte("pwned"))
	_ = ezw.Close()
	evilZipPath := filepath.Join(t.TempDir(), "evil.zip")
	_ = os.WriteFile(evilZipPath, evilZip.Bytes(), 0o644)
	if err := UnzipSafely(evilZipPath, filepath.Join(t.TempDir(), "out"), 1024*1024, 100); err == nil {
		t.Fatalf("expected zip-slip extraction to fail")
	}

	// Keep unused time import valid if needed for future timeout assertions.
	_ = time.Second
}

func TestCategoryUTF8TruncationAndYAMLScalarQuoting(t *testing.T) {
	// Multi-byte UTF-8 category name exceeding 28 bytes must never split mid-rune.
	longUTF8 := "日本語カテゴリー名前テスト文字列データ検証ツール用"
	got := normalizeExplicitCategory(longUTF8)
	if !utf8.ValidString(got) {
		t.Fatalf("normalizeExplicitCategory produced invalid UTF-8: %q", got)
	}
	if utf8.RuneCountInString(got) > maxCustomCategoryLen {
		t.Fatalf("expected <= %d runes, got %d", maxCustomCategoryLen, utf8.RuneCountInString(got))
	}

	// YAML scalar containing colons, hashes, and CR/LF must be single-line and safely quoted.
	scalar := formatYAMLScalar("key: value # comment\r\nnext line", "fallback")
	if strings.ContainsAny(scalar, "\r\n") {
		t.Fatalf("YAML scalar still contains newline: %q", scalar)
	}
	if !strings.HasPrefix(scalar, `"`) || !strings.HasSuffix(scalar, `"`) {
		t.Fatalf("expected special-char YAML scalar to be quoted, got %q", scalar)
	}
}

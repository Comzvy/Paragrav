// Package catalogue manages Paragrav Desktop's isolated skills, plugins, and
// MCP server definitions under <GeminiDir>/config/{skills,plugins,mcp_config.json}.
package catalogue

import (
	"archive/zip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"paragrav-desktop/internal/config"
	"paragrav-desktop/internal/contracts"
)

const (
	categoryGeneral          = "General"
	maxCustomCategoryLen     = 28
	vaultOwnerMarker         = ".agy-vault-owner"
	maxZipUncompressedBytes  = 100 * 1024 * 1024
	maxZipEntries            = 4096
	maxDownloadBytes         = 100 * 1024 * 1024
	maxDownloadRedirects     = 6
	defaultInstallJobTimeout = 2 * time.Minute
)

var (
	skillContainers = []string{
		"skills",
		".claude/skills",
		".gemini/skills",
		"plugin/skills",
		".agents/skills",
	}

	trustedDownloadHosts = map[string]bool{
		"github.com":                        true,
		"codeload.github.com":               true,
		"raw.githubusercontent.com":         true,
		"objects.githubusercontent.com":     true,
		"release-assets.githubusercontent.com": true,
	}

	genericCategoryPlaceholders = map[string]bool{
		"":              true,
		"custom":        true,
		"installed":     true,
		"plugin":        true,
		"skill":         true,
		"plugin skill":  true,
		"built-in":      true,
		"builtin":       true,
		"other":         true,
		"misc":          true,
		"default":       true,
		"uncategorized": true,
	}

	nonAlnumRe    = regexp.MustCompile(`[^a-z0-9]+`)
	blockScalarRe = regexp.MustCompile(`^([>|])([+-]?\d*|\d*[+-]?)$`)
	whitespaceRe  = regexp.MustCompile(`\s+`)
)

type categoryRule struct {
	category string
	keywords map[string]bool
}

func makeCategoryRule(category string, words ...string) categoryRule {
	kw := make(map[string]bool, len(words))
	for _, w := range words {
		kw[strings.ReplaceAll(strings.ToLower(w), "_", "-")] = true
	}
	return categoryRule{category: category, keywords: kw}
}

var categoryRules = []categoryRule{
	makeCategoryRule("Security",
		"security", "audit", "auditor", "semgrep", "sast", "vuln", "vulnerability",
		"cve", "auth", "oauth", "better-auth", "csrf", "xss", "sqli", "crypto",
		"pentest", "trailofbits", "hardening", "owasp", "secret", "firewall",
		"crowdstrike", "sentinelone", "virustotal", "endor", "ping-identity",
		"pingone", "auth0", "clerk",
	),
	makeCategoryRule("Testing & QA",
		"test", "testing", "e2e", "playwright", "vitest", "jest", "pytest",
		"cypress", "qa", "sentry", "bug", "bugs", "find-bugs", "crashlytics",
		"assertion", "mock", "fuzz", "coverage", "debug", "leapwork", "postman",
	),
	makeCategoryRule("Data & Databases",
		"postgres", "postgresql", "supabase", "neon", "sqlite", "mysql", "mongo",
		"mongodb", "redis", "prisma", "drizzle", "sql", "database", "databases",
		"firestore", "bigquery", "schema", "migration", "xlsx", "spreadsheet",
		"csv", "dataset", "datasets", "duckdb", "databricks", "neo4j",
	),
	makeCategoryRule("Cloud & DevOps",
		"cloudflare", "vercel", "firebase", "aws", "gcp", "azure", "terraform",
		"packer", "hashicorp", "docker", "kubernetes", "k8s", "deploy",
		"deployment", "hosting", "serverless", "workers", "durable-objects",
		"stripe", "billing", "infra", "devops", "cloud", "datadog", "dynatrace",
		"grafana", "betterstack", "incident-io", "harness", "railway", "netlify",
	),
	makeCategoryRule("UI & Design",
		"ui", "ux", "design", "frontend", "css", "tailwind", "shadcn", "figma",
		"react", "nextjs", "svelte", "vue", "astro", "impeccable", "typography",
		"layout", "mobile", "responsive", "accessibility", "a11y", "animation",
		"canvas", "canva", "remotion", "krita", "drawpile", "generative_ui",
		"theme", "brand", "components", "expo", "mobbin", "wix", "wordpress",
		"unity", "invideo", "kling",
	),
	makeCategoryRule("Web & Search",
		"search", "brave", "duckduckgo", "exa", "tavily", "firecrawl", "perplexity",
		"fetch", "scrape", "scraper", "crawler", "crawl", "browser", "seo",
		"http", "web", "youtube", "wikipedia", "rss", "serp",
	),
	makeCategoryRule("Documentation",
		"docs", "doc", "documentation", "context7", "deepwiki", "learn", "markdown",
		"obsidian", "readme", "wiki", "copywriting", "writing", "coauthoring",
		"guide", "manual", "reference", "openapi", "swagger", "prose",
	),
	makeCategoryRule("Quality & Review",
		"review", "antislop", "slop", "sepia", "eslint", "lint", "linter",
		"formatter", "prettier", "simplifier", "refactor", "clean", "hygiene",
		"quality", "filter", "standards", "best-practices", "sonarqube",
		"coderabbit", "qodo",
	),
	makeCategoryRule("Optimization",
		"rtk", "optimize", "optimization", "performance", "perf", "profiler",
		"profiling", "benchmark", "cache", "caching", "token", "tokens",
		"context-mode", "compact", "compress", "latency", "fps",
	),
	makeCategoryRule("Architecture",
		"architect", "architecture", "api-design", "system-design", "microservice",
		"microservices", "ddd", "adr", "rfc", "graphql", "grpc", "rest", "rpc",
		"pattern", "patterns", "composition", "decoupling",
	),
	makeCategoryRule("Files & Local",
		"filesystem", "file", "files", "folder", "directory", "local", "fs",
		"path", "disk", "storage", "archive", "zip", "tar", "dropbox",
	),
	makeCategoryRule("Productivity",
		"notion", "linear", "jira", "slack", "asana", "trello", "calendar",
		"gmail", "email", "planning", "plan", "todo", "task", "tasks", "notes",
		"pdf", "docx", "pptx", "office", "slides", "workflow", "automation",
		"schedule", "marketing", "comms", "handoff", "clickup", "monday",
		"docusign", "pandadoc", "intercom", "zoho", "anydo", "granola", "zapier",
	),
	makeCategoryRule("AI & Agents",
		"gemini", "gemini-api", "claude", "anthropic", "openai", "huggingface",
		"transformers", "llm", "agent", "agents", "mcp", "mcp-builder",
		"skill-creator", "prompt", "memory", "knowledge-graph",
		"sequential-thinking", "thinking", "reasoning", "rag", "vector",
		"embedding", "model", "colab", "ai", "ml", "arize", "wispr",
	),
	makeCategoryRule("Developer Tools",
		"github", "gitlab", "git", "repomix", "repo", "repository", "commit",
		"pr", "branch", "superpowers", "compound", "cli", "sdk", "code", "coding",
		"python", "fastapi", "node", "typescript", "rust", "go", "java", "kotlin",
		"swift", "rea", "reverse-engineer", "decompile", "ast", "lsp", "terminal",
		"shell", "bash",
	),
	makeCategoryRule("System",
		"paragrav", "antigravity", "agy", "system", "builtin", "runtime", "android", "shizuku",
		"rish", "daemon", "pkg", "config", "settings", "manager", "updater",
		"installer", "customizations",
	),
}

var categoryAliases = buildCategoryAliasMap()

func buildCategoryAliasMap() map[string]string {
	m := make(map[string]string, 96)
	canonicals := []string{
		"AI & Agents", "Architecture", "Cloud & DevOps", "Data & Databases",
		"Developer Tools", "Documentation", "Files & Local", "Optimization",
		"Productivity", "Quality & Review", "Security", "System",
		"Testing & QA", "UI & Design", "Web & Search", categoryGeneral,
	}
	for _, c := range canonicals {
		lower := strings.ToLower(c)
		m[lower] = c
		m[whitespaceRe.ReplaceAllString(strings.ReplaceAll(lower, "&", "and"), " ")] = c
	}
	aliases := map[string]string{
		"ui & visual": "UI & Design", "ui and visual": "UI & Design", "ui": "UI & Design",
		"ux": "UI & Design", "ui/ux": "UI & Design", "design": "UI & Design",
		"frontend": "UI & Design", "accessibility": "UI & Design",
		"quality & filter": "Quality & Review", "quality and filter": "Quality & Review",
		"quality": "Quality & Review", "review": "Quality & Review",
		"code review": "Quality & Review", "linting": "Quality & Review",
		"development": "Developer Tools", "engineering": "Developer Tools",
		"dev tools": "Developer Tools", "devtools": "Developer Tools", "coding": "Developer Tools",
		"data": "Data & Databases", "database": "Data & Databases",
		"databases": "Data & Databases", "db": "Data & Databases",
		"performance": "Optimization", "perf": "Optimization",
		"testing": "Testing & QA", "qa": "Testing & QA", "test": "Testing & QA",
		"system guide": "System", "core": "System", "runtime": "System",
		"copywriting": "Documentation", "docs": "Documentation", "writing": "Documentation",
		"cloud": "Cloud & DevOps", "devops": "Cloud & DevOps",
		"infrastructure": "Cloud & DevOps", "infra": "Cloud & DevOps",
		"sec": "Security", "audit": "Security", "auth": "Security",
		"files": "Files & Local", "filesystem": "Files & Local", "local": "Files & Local",
		"web": "Web & Search", "search": "Web & Search", "browser": "Web & Search",
		"ai": "AI & Agents", "agents": "AI & Agents", "llm": "AI & Agents", "ml": "AI & Agents",
		"arch": "Architecture", "system design": "Architecture",
		"workflow": "Productivity", "automation": "Productivity", "office": "Productivity",
	}
	for k, v := range aliases {
		m[k] = v
	}
	return m
}

// Manager implements contracts.CatalogueService over Paragrav Desktop's
// isolated <GeminiDir>/config directory tree.
type Manager struct {
	paths         *config.Paths
	events        contracts.EventPublisher
	httpClient    *http.Client
	allowTestHost string // test-only override for httptest archive servers

	jobsMu     sync.Mutex
	activeJobs map[string]bool
	wg         sync.WaitGroup

	mcpMu sync.Mutex
}

var _ contracts.CatalogueService = (*Manager)(nil)

// NewManager constructs a CatalogueService bound strictly to paths.
func NewManager(paths *config.Paths, events contracts.EventPublisher) *Manager {
	return &Manager{
		paths:  paths,
		events: events,
		httpClient: &http.Client{
			Timeout: 60 * time.Second,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		activeJobs: make(map[string]bool),
	}
}

// WaitForJobs waits until all background installation goroutines complete.
func (m *Manager) WaitForJobs() {
	m.wg.Wait()
}

// ListInstalledJSON returns a JSON snapshot of installed plugins, skills,
// built-in skills, and secret-redacted MCP servers under paths.GeminiDir.
func (m *Manager) ListInstalledJSON() string {
	resp := make(map[string]any)
	if m.paths == nil {
		return marshalJSONString(map[string]any{
			"ok":    false,
			"error": "App files directory unavailable",
		})
	}
	pluginsDir := m.paths.PluginsDir
	skillsDir := m.paths.SkillsDir
	builtinDir := filepath.Join(m.paths.AppDataDir, "builtin", "skills")

	pluginNames := listSubdirNames(pluginsDir, false)
	skillNames := listSubdirNames(skillsDir, true)
	builtinNames := listSubdirNames(builtinDir, false)

	resp["ok"] = true
	resp["plugins"] = pluginNames
	resp["skills"] = skillNames
	resp["builtinSkills"] = builtinNames
	resp["pluginDetails"] = collectPluginDetails(pluginsDir, pluginNames)
	resp["skillDetails"] = collectSkillDetails(skillsDir, skillNames, builtinDir, builtinNames)
	m.appendInstalledMcpFields(resp)
	return marshalJSONString(resp)
}

// InstallItemAsync handles synchronous MCP actions (kind == "mcp") and starts
// background installation jobs for skills and plugins, emitting __onAgCatalogueEvent
// updates through the configured EventPublisher.
func (m *Manager) InstallItemAsync(_ context.Context, itemJSON string) string {
	if m.paths == nil {
		return marshalJSONString(map[string]any{
			"ok":    false,
			"error": "App files directory unavailable",
		})
	}
	if strings.TrimSpace(itemJSON) == "" {
		return marshalJSONString(map[string]any{
			"ok":    false,
			"error": "Empty itemJson",
		})
	}
	var req map[string]any
	if err := json.Unmarshal([]byte(itemJSON), &req); err != nil || req == nil {
		return marshalJSONString(map[string]any{
			"ok":    false,
			"error": "Invalid itemJson",
		})
	}
	if strings.EqualFold(strings.TrimSpace(safeStringField(req, "kind")), "mcp") {
		return m.handleMcpRequest(req)
	}

	safeID := SanitizeID(safeStringField(req, "id"))
	if safeID == "" {
		return marshalJSONString(map[string]any{
			"ok":    false,
			"error": "Invalid item id",
		})
	}
	name := strings.TrimSpace(safeStringField(req, "name"))
	if name == "" {
		name = safeID
	}
	description := safeStringField(req, "description")
	isPlugin, _ := req["isPlugin"].(bool)
	repoURL := strings.TrimSpace(safeStringField(req, "repoUrl"))
	subPath := strings.TrimSpace(safeStringField(req, "subPath"))

	lockKey := buildJobLockKey(isPlugin, safeID)
	m.jobsMu.Lock()
	if m.activeJobs[lockKey] {
		m.jobsMu.Unlock()
		return marshalJSONString(map[string]any{
			"ok":    false,
			"error": "Installation already in progress for " + safeID,
		})
	}
	m.activeJobs[lockKey] = true
	m.jobsMu.Unlock()

	jobID, err := config.GenerateUUIDv4()
	if err != nil {
		jobID = fmt.Sprintf("job-%d", time.Now().UnixNano())
	}

	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		defer func() {
			m.jobsMu.Lock()
			delete(m.activeJobs, lockKey)
			m.jobsMu.Unlock()
		}()

		jobCtx, cancel := context.WithTimeout(context.Background(), defaultInstallJobTimeout)
		defer cancel()

		m.emitEvent(jobID, safeID, isPlugin, "starting", "Starting installation of "+name+"...", false, true)
		var installErr error
		if isPlugin {
			installErr = m.installPlugin(jobCtx, jobID, safeID, name, description, repoURL)
		} else {
			installErr = m.installSkill(jobCtx, jobID, safeID, name, description, repoURL, subPath)
		}
		if installErr != nil {
			m.emitEvent(jobID, safeID, isPlugin, "error", "Failed: "+installErr.Error(), true, false)
			return
		}
		kindLabel := "Skill "
		if isPlugin {
			kindLabel = "Plugin "
		}
		m.emitEvent(jobID, safeID, isPlugin, "done", kindLabel+name+" installed and ready.", true, true)
	}()

	return marshalJSONString(map[string]any{
		"ok":    true,
		"jobId": jobID,
		"id":    safeID,
	})
}

// UninstallItem removes an installed skill or plugin safely from <GeminiDir>/config/.
func (m *Manager) UninstallItem(id string, isPlugin bool) string {
	if m.paths == nil {
		return marshalJSONString(map[string]any{
			"ok":    false,
			"error": "App files directory unavailable",
		})
	}
	safeID := SanitizeID(id)
	if safeID == "" {
		return marshalJSONString(map[string]any{
			"ok":    false,
			"error": "Invalid item id",
		})
	}
	lockKey := buildJobLockKey(isPlugin, safeID)
	m.jobsMu.Lock()
	if m.activeJobs[lockKey] {
		m.jobsMu.Unlock()
		return marshalJSONString(map[string]any{
			"ok":    false,
			"error": "Operation already in progress for " + safeID,
		})
	}
	m.activeJobs[lockKey] = true
	m.jobsMu.Unlock()
	defer func() {
		m.jobsMu.Lock()
		delete(m.activeJobs, lockKey)
		m.jobsMu.Unlock()
	}()

	parent := m.paths.SkillsDir
	if isPlugin {
		parent = m.paths.PluginsDir
	}
	target, err := ResolveSafeChildDir(parent, safeID)
	if err != nil {
		return marshalJSONString(map[string]any{
			"ok":    false,
			"error": "Invalid target path",
		})
	}
	if err := DeleteRecursiveNoFollow(target); err != nil {
		return marshalJSONString(map[string]any{
			"ok":    false,
			"error": err.Error(),
		})
	}
	return marshalJSONString(map[string]any{
		"ok": true,
		"id": safeID,
	})
}

// InstallLocalPlugin creates a local plugin folder under <GeminiDir>/config/plugins/<uid>.
func (m *Manager) InstallLocalPlugin(uid, name, description string) string {
	if m.paths == nil {
		return marshalJSONString(map[string]any{
			"ok":    false,
			"error": "App files directory unavailable",
		})
	}
	safeUID := SanitizeID(uid)
	if safeUID == "" {
		return marshalJSONString(map[string]any{
			"ok":    false,
			"error": "Invalid plugin uid",
		})
	}
	pluginsDir := m.paths.PluginsDir
	if err := os.MkdirAll(pluginsDir, 0o755); err != nil {
		return marshalJSONString(map[string]any{
			"ok":    false,
			"error": "Cannot create plugins directory",
		})
	}
	pluginDir, err := ResolveSafeChildDir(pluginsDir, safeUID)
	if err != nil || isSymlink(pluginDir) {
		return marshalJSONString(map[string]any{
			"ok":    false,
			"error": "Invalid plugin path",
		})
	}
	if err := os.MkdirAll(pluginDir, 0o755); err != nil {
		return marshalJSONString(map[string]any{
			"ok":    false,
			"error": "Cannot create plugin directory",
		})
	}
	if !isStrictChildPath(pluginsDir, pluginDir) {
		return marshalJSONString(map[string]any{
			"ok":    false,
			"error": "Invalid plugin path",
		})
	}

	resolvedName := name
	if resolvedName == "" {
		resolvedName = safeUID
	}
	metaBytes, err := json.MarshalIndent(map[string]any{
		"uid":         safeUID,
		"name":        resolvedName,
		"description": description,
		"version":     "1.0.0",
	}, "", "  ")
	if err != nil {
		return marshalJSONString(map[string]any{"ok": false, "error": err.Error()})
	}
	metaBytes = append(metaBytes, '\n')
	if err := config.WriteTextFileAtomic(filepath.Join(pluginDir, "plugin.json"), metaBytes); err != nil {
		return marshalJSONString(map[string]any{"ok": false, "error": err.Error()})
	}

	skillDir := filepath.Join(pluginDir, "skills", safeUID)
	if !isStrictChildPath(pluginDir, skillDir) || isSymlink(skillDir) {
		return marshalJSONString(map[string]any{
			"ok":    false,
			"error": "Invalid skill path",
		})
	}
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		return marshalJSONString(map[string]any{
			"ok":    false,
			"error": "Cannot create skill directory",
		})
	}
	cleanDesc := formatYAMLScalar(description, safeUID)
	skillMd := fmt.Sprintf("---\nname: %s\ndescription: %s\n---\n\n# %s\n\n%s\n", safeUID, cleanDesc, resolvedName, description)
	if err := config.WriteTextFileAtomic(filepath.Join(skillDir, "SKILL.md"), []byte(skillMd)); err != nil {
		return marshalJSONString(map[string]any{"ok": false, "error": err.Error()})
	}
	return `{"ok":true}`
}

// RemoveLocalPlugin deletes a local plugin folder under <GeminiDir>/config/plugins/<uid>.
func (m *Manager) RemoveLocalPlugin(uid string) string {
	if m.paths == nil {
		return marshalJSONString(map[string]any{
			"ok":    false,
			"error": "App files directory unavailable",
		})
	}
	safeUID := SanitizeID(uid)
	if safeUID == "" {
		return marshalJSONString(map[string]any{
			"ok":    false,
			"error": "Invalid plugin uid",
		})
	}
	pluginDir, err := ResolveSafeChildDir(m.paths.PluginsDir, safeUID)
	if err != nil {
		return marshalJSONString(map[string]any{
			"ok":    false,
			"error": "Invalid plugin path",
		})
	}
	if err := DeleteRecursiveNoFollow(pluginDir); err != nil {
		return marshalJSONString(map[string]any{
			"ok":    false,
			"error": err.Error(),
		})
	}
	return `{"ok":true}`
}

func (m *Manager) emitEvent(jobID, id string, isPlugin bool, status, message string, done, ok bool) {
	if m.events == nil {
		return
	}
	m.events.Publish(contracts.BridgeEvent{
		Callback: "__onAgCatalogueEvent",
		Args: []any{
			map[string]any{
				"jobId":    jobID,
				"id":       id,
				"isPlugin": isPlugin,
				"status":   status,
				"message":  message,
				"done":     done,
				"ok":       ok,
			},
		},
	})
}

func (m *Manager) installPlugin(ctx context.Context, jobID, safeID, name, description, repoURL string) error {
	pluginsDir := m.paths.PluginsDir
	if err := os.MkdirAll(pluginsDir, 0o755); err != nil {
		return fmt.Errorf("Cannot create plugins directory")
	}
	targetDir, err := ResolveSafeChildDir(pluginsDir, safeID)
	if err != nil {
		return fmt.Errorf("Unsafe plugin target path")
	}
	if repoURL == "" {
		if err := os.MkdirAll(targetDir, 0o755); err != nil {
			return fmt.Errorf("Cannot create plugin directory")
		}
		return ensurePluginManifestAndRules(targetDir, safeID, name, description, "")
	}

	workDir, err := m.createTempWorkDir("cat_plugin_")
	if err != nil {
		return err
	}
	defer DeleteRecursiveNoFollow(workDir)

	archiveURL, err := m.resolveGitHubArchiveURL(repoURL)
	if err != nil {
		return err
	}
	zipFile := filepath.Join(workDir, "repo.zip")
	extractDir := filepath.Join(workDir, "extracted")
	m.emitEvent(jobID, safeID, true, "downloading", "Downloading "+name+" archive...", false, true)
	if err := m.downloadToFile(ctx, archiveURL, zipFile); err != nil {
		return err
	}

	m.emitEvent(jobID, safeID, true, "extracting", "Unpacking plugin files & skills...", false, true)
	if err := UnzipSafely(zipFile, extractDir, maxZipUncompressedBytes, maxZipEntries); err != nil {
		return err
	}
	repoRoot := findSingleRootDir(extractDir)

	if err := DeleteRecursiveNoFollow(targetDir); err != nil {
		return err
	}
	if err := copyDirectory(repoRoot, targetDir); err != nil {
		return err
	}
	if err := ensurePluginManifestAndRules(targetDir, safeID, name, description, repoRoot); err != nil {
		return err
	}
	return m.unpackContainerSkills(repoRoot, filepath.Join(targetDir, "skills"), false, "", false)
}

func (m *Manager) installSkill(ctx context.Context, jobID, safeID, name, description, repoURL, subPath string) error {
	skillsDir := m.paths.SkillsDir
	if err := os.MkdirAll(skillsDir, 0o755); err != nil {
		return fmt.Errorf("Cannot create skills directory")
	}
	targetDir, err := ResolveSafeChildDir(skillsDir, safeID)
	if err != nil {
		return fmt.Errorf("Unsafe skill target path")
	}

	if repoURL == "" {
		m.emitEvent(jobID, safeID, false, "extracting", "Deploying built-in skill assets...", false, true)
		builtinSrc := m.findBuiltinSkillDir(safeID)
		if err := DeleteRecursiveNoFollow(targetDir); err != nil {
			return err
		}
		if builtinSrc != "" {
			if err := copyDirectory(builtinSrc, targetDir); err != nil {
				return err
			}
		} else if err := os.MkdirAll(targetDir, 0o755); err != nil {
			return err
		}
		return ensureSkillMd(targetDir, safeID, name, description)
	}

	workDir, err := m.createTempWorkDir("cat_skill_")
	if err != nil {
		return err
	}
	defer DeleteRecursiveNoFollow(workDir)

	archiveURL, err := m.resolveGitHubArchiveURL(repoURL)
	if err != nil {
		return err
	}
	zipFile := filepath.Join(workDir, "repo.zip")
	extractDir := filepath.Join(workDir, "extracted")
	m.emitEvent(jobID, safeID, false, "downloading", "Downloading "+name+" from GitHub...", false, true)
	if err := m.downloadToFile(ctx, archiveURL, zipFile); err != nil {
		return err
	}

	m.emitEvent(jobID, safeID, false, "extracting", "Extracting skill files...", false, true)
	if err := UnzipSafely(zipFile, extractDir, maxZipUncompressedBytes, maxZipEntries); err != nil {
		return err
	}
	repoRoot := findSingleRootDir(extractDir)

	if err := DeleteRecursiveNoFollow(targetDir); err != nil {
		return err
	}
	if subPath != "" {
		cleanSub := strings.Trim(strings.ReplaceAll(subPath, `\`, "/"), "/")
		if cleanSub == "" || strings.Contains(cleanSub, "..") || strings.ContainsRune(cleanSub, '\x00') {
			return fmt.Errorf("Unsafe subPath: %s", subPath)
		}
		subDir := filepath.Join(repoRoot, filepath.FromSlash(cleanSub))
		if !isStrictChildPath(repoRoot, subDir) {
			return fmt.Errorf("Skill subPath escapes repository root: %s", cleanSub)
		}
		info, err := os.Stat(subDir)
		if err != nil || !info.IsDir() {
			return fmt.Errorf("Skill subPath not found in repository: %s", cleanSub)
		}
		if err := copyDirectory(subDir, targetDir); err != nil {
			return err
		}
	} else {
		if err := copyDirectory(repoRoot, targetDir); err != nil {
			return err
		}
		if err := m.unpackContainerSkills(repoRoot, skillsDir, true, safeID, true); err != nil {
			return err
		}
	}
	return ensureSkillMd(targetDir, safeID, name, description)
}

func (m *Manager) findBuiltinSkillDir(safeID string) string {
	builtinRoot := filepath.Join(m.paths.AppDataDir, "builtin", "skills")
	info, err := os.Stat(builtinRoot)
	if err != nil || !info.IsDir() {
		return ""
	}
	candidates := []string{
		safeID,
		strings.ReplaceAll(safeID, "-", "_"),
		strings.ReplaceAll(safeID, "_", "-"),
	}
	for _, cand := range candidates {
		child, err := ResolveSafeChildDir(builtinRoot, cand)
		if err != nil {
			continue
		}
		if st, err := os.Stat(child); err == nil && st.IsDir() {
			return child
		}
	}
	return ""
}

func (m *Manager) unpackContainerSkills(repoRoot, destSkillsDir string, requireSkillMd bool, ownerSkillID string, sharedSkillsDir bool) error {
	if repoRoot == "" {
		return nil
	}
	for _, rel := range skillContainers {
		sdir := filepath.Join(repoRoot, filepath.FromSlash(rel))
		entries, err := os.ReadDir(sdir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			cname := SanitizeID(entry.Name())
			if cname == "" {
				continue
			}
			childPath := filepath.Join(sdir, entry.Name())
			if isSymlink(childPath) {
				continue
			}
			if requireSkillMd {
				if st, err := os.Stat(filepath.Join(childPath, "SKILL.md")); err != nil || st.IsDir() {
					continue
				}
			}
			if sharedSkillsDir && cname == ownerSkillID {
				continue
			}

			childLockKey := buildJobLockKey(false, cname)
			acquired := false
			if sharedSkillsDir {
				m.jobsMu.Lock()
				if m.activeJobs[childLockKey] {
					m.jobsMu.Unlock()
					continue
				}
				m.activeJobs[childLockKey] = true
				m.jobsMu.Unlock()
				acquired = true
			}
			func() {
				if acquired {
					defer func() {
						m.jobsMu.Lock()
						delete(m.activeJobs, childLockKey)
						m.jobsMu.Unlock()
					}()
				}
				if err := os.MkdirAll(destSkillsDir, 0o755); err != nil {
					return
				}
				outChild, err := ResolveSafeChildDir(destSkillsDir, cname)
				if err != nil {
					return
				}
				if sharedSkillsDir && !canOverwriteSharedSkill(outChild, ownerSkillID) {
					return
				}
				absOut, _ := filepath.Abs(outChild)
				absSrc, _ := filepath.Abs(childPath)
				if samePath(absOut, absSrc) {
					return
				}
				_ = DeleteRecursiveNoFollow(outChild)
				if err := copyDirectory(childPath, outChild); err != nil {
					return
				}
				if sharedSkillsDir && ownerSkillID != "" {
					_ = config.WriteTextFileAtomic(filepath.Join(outChild, vaultOwnerMarker), []byte(ownerSkillID+"\n"))
				}
			}()
		}
	}
	return nil
}

func canOverwriteSharedSkill(outChild, ownerSkillID string) bool {
	if _, err := os.Lstat(outChild); os.IsNotExist(err) {
		return true
	}
	if ownerSkillID == "" {
		return false
	}
	markerBytes, err := os.ReadFile(filepath.Join(outChild, vaultOwnerMarker))
	if err != nil {
		return false
	}
	return strings.TrimSpace(string(markerBytes)) == ownerSkillID
}

func ensureSkillMd(skillDir, safeID, name, description string) error {
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		return err
	}
	skillMd := filepath.Join(skillDir, "SKILL.md")
	if st, err := os.Stat(skillMd); err == nil && !st.IsDir() {
		return nil
	}
	cleanDesc := sanitizeSingleLine(description)
	if cleanDesc == "" {
		cleanDesc = safeID
	}
	yamlDesc := formatYAMLScalar(cleanDesc, safeID)
	title := sanitizeSingleLine(name)
	if title == "" {
		title = safeID
	}
	content := fmt.Sprintf("---\nname: %s\ndescription: %s\n---\n\n# %s\n\n%s\n", safeID, yamlDesc, title, cleanDesc)
	return config.WriteTextFileAtomic(skillMd, []byte(content))
}

func sanitizeSingleLine(raw string) string {
	s := strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ", "\x00", "").Replace(raw)
	return strings.TrimSpace(s)
}

func formatYAMLScalar(raw, fallback string) string {
	clean := sanitizeSingleLine(raw)
	if clean == "" {
		clean = fallback
	}
	if strings.ContainsAny(clean, ":#{}[]&*!|>'\"%@`") || strings.HasPrefix(clean, "-") || strings.HasPrefix(clean, "?") {
		b, err := json.Marshal(clean)
		if err == nil {
			return string(b)
		}
	}
	return clean
}

func ensurePluginManifestAndRules(targetDir, safeID, name, description, repoRoot string) error {
	rootManifest := filepath.Join(targetDir, "plugin.json")
	if st, err := os.Stat(rootManifest); err != nil || st.IsDir() {
		altCandidates := []string{
			filepath.Join(targetDir, ".paragrav-plugin", "plugin.json"),
			filepath.Join(targetDir, ".antigravity-plugin", "plugin.json"),
			filepath.Join(targetDir, ".claude-plugin", "plugin.json"),
		}
		copied := false
		for _, alt := range altCandidates {
			if st, err := os.Stat(alt); err == nil && !st.IsDir() {
				if err := copyFile(alt, rootManifest); err != nil {
					return err
				}
				copied = true
				break
			}
		}
		if !copied {
			displayName := name
			if displayName == "" {
				displayName = safeID
			}
			metaBytes, err := json.MarshalIndent(map[string]any{
				"uid":         safeID,
				"name":        safeID,
				"displayName": displayName,
				"version":     "1.0.0",
				"description": description,
			}, "", "  ")
			if err != nil {
				return err
			}
			metaBytes = append(metaBytes, '\n')
			if err := config.WriteTextFileAtomic(rootManifest, metaBytes); err != nil {
				return err
			}
		}
	}

	rulesDir := filepath.Join(targetDir, "rules")
	if err := os.MkdirAll(rulesDir, 0o755); err != nil {
		return err
	}
	agentsMd := filepath.Join(rulesDir, "AGENTS.md")
	if st, err := os.Stat(agentsMd); err == nil && !st.IsDir() {
		return nil
	}
	srcRule := ""
	if st, err := os.Stat(filepath.Join(rulesDir, "antislop.md")); err == nil && !st.IsDir() {
		srcRule = filepath.Join(rulesDir, "antislop.md")
	}
	if srcRule == "" {
		if entries, err := os.ReadDir(rulesDir); err == nil {
			names := make([]string, 0, len(entries))
			for _, e := range entries {
				if !e.IsDir() && strings.HasSuffix(strings.ToLower(e.Name()), ".md") {
					names = append(names, e.Name())
				}
			}
			sort.Strings(names)
			if len(names) > 0 {
				srcRule = filepath.Join(rulesDir, names[0])
			}
		}
	}
	if srcRule == "" {
		searchBase := repoRoot
		if searchBase == "" {
			searchBase = targetDir
		}
		for _, cand := range []string{"AGENTS.md", "GEMINI.md", "CLAUDE.md", "README.md"} {
			p := filepath.Join(searchBase, cand)
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				srcRule = p
				break
			}
		}
	}
	if srcRule != "" {
		return copyFile(srcRule, agentsMd)
	}
	title := name
	if title == "" {
		title = safeID
	}
	desc := description
	if desc == "" {
		desc = title
	}
	return config.WriteTextFileAtomic(agentsMd, []byte(fmt.Sprintf("# %s\n\n%s\n", title, desc)))
}

// ---------------------------------------------------------------------------
// Scanning, Frontmatter & Category Classification
// ---------------------------------------------------------------------------

func listSubdirNames(dir string, requireNonEmptyOrSkillMd bool) []string {
	names := make([]string, 0)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return names
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		name := entry.Name()
		if strings.HasPrefix(name, ".") ||
			strings.HasPrefix(name, "plugin-clone-") ||
			strings.HasPrefix(name, "skill-clone-") ||
			strings.HasPrefix(name, "slop-tmp-") {
			continue
		}
		if requireNonEmptyOrSkillMd {
			childDir := filepath.Join(dir, name)
			skillMd := filepath.Join(childDir, "SKILL.md")
			if st, err := os.Stat(skillMd); err != nil || st.IsDir() {
				inner, rErr := os.ReadDir(childDir)
				if rErr != nil || len(inner) == 0 {
					continue
				}
			}
		}
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func collectPluginDetails(pluginsDir string, pluginNames []string) []map[string]any {
	out := make([]map[string]any, 0, len(pluginNames))
	for _, id := range pluginNames {
		dir := filepath.Join(pluginsDir, id)
		name := id
		displayName := ""
		description := ""
		version := ""
		explicitCategory := ""
		tags := []string{}

		manifest := readPluginManifestJSON(dir)
		if manifest != nil {
			if mName := strings.TrimSpace(safeStringField(manifest, "name")); mName != "" {
				name = mName
			}
			if mDisp := strings.TrimSpace(safeStringField(manifest, "displayName")); mDisp != "" {
				displayName = mDisp
			}
			if mDesc := strings.TrimSpace(safeStringField(manifest, "description")); mDesc != "" {
				description = mDesc
			}
			if mVer := strings.TrimSpace(safeStringField(manifest, "version")); mVer != "" {
				version = mVer
			}
			explicitCategory = strings.TrimSpace(safeStringField(manifest, "category"))
			tags = extractManifestTags(manifest)
		}
		resolvedDisplay := displayName
		if resolvedDisplay == "" {
			resolvedDisplay = name
		}
		category := DetectCategory(
			explicitCategory, id, name, resolvedDisplay, tags,
			"", nil, "", "", "", description,
		)

		childSkillSet := make(map[string]bool)
		childSkills := make([]string, 0)
		for _, rel := range skillContainers {
			for _, sk := range listSubdirNames(filepath.Join(dir, filepath.FromSlash(rel)), true) {
				if !childSkillSet[sk] {
					childSkillSet[sk] = true
					childSkills = append(childSkills, sk)
				}
			}
		}
		sort.Strings(childSkills)

		ruleEntries, _ := os.ReadDir(filepath.Join(dir, "rules"))
		out = append(out, map[string]any{
			"id":          id,
			"name":        name,
			"displayName": resolvedDisplay,
			"description": description,
			"version":     version,
			"category":    category,
			"tags":        tags,
			"skills":      childSkills,
			"hasRules":    len(ruleEntries) > 0,
			"hasHooks":    hasPluginHooks(dir, manifest),
		})
	}
	return out
}

func hasPluginHooks(pluginDir string, manifest map[string]any) bool {
	if pluginDir != "" {
		if entries, err := os.ReadDir(filepath.Join(pluginDir, "hooks")); err == nil && len(entries) > 0 {
			return true
		}
		for _, rel := range []string{"hooks.json", filepath.Join(".claude-plugin", "hooks.json")} {
			if st, err := os.Stat(filepath.Join(pluginDir, rel)); err == nil && !st.IsDir() {
				return true
			}
		}
	}
	if manifest != nil {
		if raw, ok := manifest["hooks"]; ok && raw != nil {
			switch v := raw.(type) {
			case []any:
				if len(v) > 0 {
					return true
				}
			case map[string]any:
				if len(v) > 0 {
					return true
				}
			case string:
				t := strings.TrimSpace(v)
				if t != "" && t != "[]" && t != "{}" && t != "false" {
					return true
				}
			case bool:
				if v {
					return true
				}
			}
		}
	}
	return false
}

func collectSkillDetails(skillsDir string, skillNames []string, builtinDir string, builtinNames []string) []map[string]any {
	out := make([]map[string]any, 0, len(skillNames)+len(builtinNames))
	out = appendSkillDetails(out, skillsDir, skillNames, false)
	out = appendSkillDetails(out, builtinDir, builtinNames, true)
	return out
}

func appendSkillDetails(out []map[string]any, baseDir string, names []string, isBuiltin bool) []map[string]any {
	for _, id := range names {
		dir := filepath.Join(baseDir, id)
		name := id
		description := ""
		explicitCategory := ""
		tags := []string{}
		skillMd := filepath.Join(dir, "SKILL.md")
		if head, err := readBoundedUTF8(skillMd, 8192); err == nil && head != "" {
			fm := ParseSkillFrontmatter(head)
			if fm.Name != "" {
				name = fm.Name
			}
			if fm.Description != "" {
				description = fm.Description
			}
			explicitCategory = fm.Category
			tags = fm.Tags
		}
		category := DetectCategory(
			explicitCategory, id, name, "", tags,
			"", nil, "", "", "", description,
		)
		out = append(out, map[string]any{
			"id":          id,
			"name":        name,
			"description": description,
			"isBuiltin":   isBuiltin,
			"category":    category,
			"tags":        tags,
		})
	}
	return out
}

func readPluginManifestJSON(pluginDir string) map[string]any {
	candidates := []string{
		"plugin.json",
		filepath.Join(".paragrav-plugin", "plugin.json"),
		filepath.Join(".antigravity-plugin", "plugin.json"),
		filepath.Join(".claude-plugin", "plugin.json"),
	}
	for _, rel := range candidates {
		raw, err := readBoundedUTF8(filepath.Join(pluginDir, rel), 65536)
		if err != nil || raw == "" {
			continue
		}
		var obj map[string]any
		if err := json.Unmarshal([]byte(raw), &obj); err == nil && obj != nil {
			return obj
		}
	}
	return nil
}

func readBoundedUTF8(path string, maxBytes int64) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxBytes))
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func extractManifestTags(manifest map[string]any) []string {
	out := make([]string, 0)
	if manifest == nil {
		return out
	}
	seen := make(map[string]bool)
	for _, field := range []string{"tags", "keywords"} {
		raw, ok := manifest[field]
		if !ok || raw == nil {
			continue
		}
		switch v := raw.(type) {
		case []any:
			for _, item := range v {
				if s, ok := item.(string); ok {
					addUniqueTag(s, &out, seen)
				}
			}
		case string:
			for _, part := range strings.Split(v, ",") {
				addUniqueTag(part, &out, seen)
			}
		}
	}
	return out
}

func addUniqueTag(raw string, out *[]string, seen map[string]bool) {
	cleaned := unquoteYAMLScalar(strings.TrimSpace(raw))
	if cleaned == "" {
		return
	}
	key := strings.ToLower(cleaned)
	if !seen[key] {
		seen[key] = true
		*out = append(*out, cleaned)
	}
}

// SkillFrontmatter holds parsed YAML frontmatter fields from SKILL.md.
type SkillFrontmatter struct {
	Name        string
	Description string
	Category    string
	Tags        []string
}

// ParseSkillFrontmatter parses name, description, category, and tags from a SKILL.md header.
func ParseSkillFrontmatter(head string) SkillFrontmatter {
	fm := SkillFrontmatter{Tags: []string{}}
	if head == "" {
		return fm
	}
	normalized := strings.TrimPrefix(head, "\uFEFF")
	lines := strings.Split(strings.ReplaceAll(normalized, "\r\n", "\n"), "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
		return fm
	}
	endLine := len(lines)
	for idx := 1; idx < len(lines); idx++ {
		t := strings.TrimSpace(lines[idx])
		if t == "---" || t == "..." {
			endLine = idx
			break
		}
	}

	seenTags := make(map[string]bool)
	metaCategory := ""
	inMetadata := false
	metadataIndent := 0
	for i := 1; i < endLine; i++ {
		line := lines[i]
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		indent := countLeadingSpaces(line)
		if indent == 0 {
			inMetadata = false
		} else if !inMetadata || indent <= metadataIndent {
			continue
		}
		colon := strings.IndexByte(trimmed, ':')
		if colon <= 0 {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(trimmed[:colon]))
		rawVal := strings.TrimSpace(trimmed[colon+1:])

		if indent == 0 && key == "metadata" && rawVal == "" {
			inMetadata = true
			metadataIndent = indent
			continue
		}

		switch {
		case indent == 0 && key == "name":
			fm.Name = unquoteYAMLScalar(rawVal)
		case indent == 0 && key == "description":
			desc, nextIdx := parseYAMLMultilineScalar(lines, i, endLine, indent, rawVal)
			fm.Description = desc
			i = nextIdx
		case key == "category":
			parsedCat := unquoteYAMLScalar(rawVal)
			if indent == 0 {
				fm.Category = parsedCat
			} else if metaCategory == "" {
				metaCategory = parsedCat
			}
		case key == "tags" || key == "keywords":
			nextIdx := parseYAMLStringList(lines, i, endLine, indent, rawVal, &fm.Tags, seenTags)
			i = nextIdx
		}
	}
	if fm.Category == "" && metaCategory != "" {
		fm.Category = metaCategory
	}
	return fm
}

func countLeadingSpaces(line string) int {
	count := 0
	for i := 0; i < len(line); i++ {
		switch line[i] {
		case ' ':
			count++
		case '\t':
			count += 2
		default:
			return count
		}
	}
	return count
}

func leadingWhitespaceChars(line string) int {
	i := 0
	for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
		i++
	}
	return i
}

func parseYAMLMultilineScalar(lines []string, startIdx, endLine, keyIndent int, rawVal string) (string, int) {
	if blockScalarRe.MatchString(rawVal) {
		literal := rawVal[0] == '|'
		blockLines := make([]string, 0)
		baseIndent := -1
		idx := startIdx + 1
		for idx < endLine {
			ln := lines[idx]
			if strings.TrimSpace(ln) == "" {
				blockLines = append(blockLines, "")
				idx++
				continue
			}
			ind := countLeadingSpaces(ln)
			if ind <= keyIndent {
				break
			}
			if baseIndent < 0 {
				baseIndent = ind
			}
			strip := baseIndent
			if lw := leadingWhitespaceChars(ln); lw < strip {
				strip = lw
			}
			blockLines = append(blockLines, ln[strip:])
			idx++
		}
		return formatYAMLBlockLines(blockLines, literal), idx - 1
	}

	if rawVal == "" {
		parts := make([]string, 0)
		idx := startIdx + 1
		for idx < endLine {
			ln := lines[idx]
			tr := strings.TrimSpace(ln)
			if tr == "" {
				idx++
				continue
			}
			if countLeadingSpaces(ln) <= keyIndent {
				break
			}
			parts = append(parts, tr)
			idx++
		}
		return strings.TrimSpace(strings.Join(parts, " ")), idx - 1
	}

	if (strings.HasPrefix(rawVal, `"`) && strings.HasSuffix(rawVal, `"`) && len(rawVal) >= 2) ||
		(strings.HasPrefix(rawVal, `'`) && strings.HasSuffix(rawVal, `'`) && len(rawVal) >= 2) {
		return unquoteYAMLScalar(rawVal), startIdx
	}

	parts := []string{rawVal}
	idx := startIdx + 1
	for idx < endLine {
		ln := lines[idx]
		tr := strings.TrimSpace(ln)
		if tr == "" || countLeadingSpaces(ln) <= keyIndent {
			break
		}
		parts = append(parts, tr)
		idx++
	}
	return strings.TrimSpace(strings.Join(parts, " ")), idx - 1
}

func formatYAMLBlockLines(blockLines []string, literal bool) string {
	start := 0
	for start < len(blockLines) && strings.TrimSpace(blockLines[start]) == "" {
		start++
	}
	end := len(blockLines)
	for end > start && strings.TrimSpace(blockLines[end-1]) == "" {
		end--
	}
	if start >= end {
		return ""
	}
	if literal {
		return strings.TrimSpace(strings.Join(blockLines[start:end], "\n"))
	}
	var sb strings.Builder
	prevBlank := false
	for i := start; i < end; i++ {
		tr := strings.TrimSpace(blockLines[i])
		if tr == "" {
			prevBlank = true
			continue
		}
		if sb.Len() > 0 {
			if prevBlank {
				sb.WriteByte('\n')
			} else {
				sb.WriteByte(' ')
			}
		}
		sb.WriteString(tr)
		prevBlank = false
	}
	return strings.TrimSpace(sb.String())
}

func parseYAMLStringList(lines []string, startIdx, endLine, keyIndent int, rawVal string, out *[]string, seen map[string]bool) int {
	if rawVal != "" {
		inner := rawVal
		if strings.HasPrefix(inner, "[") && strings.HasSuffix(inner, "]") && len(inner) >= 2 {
			inner = strings.TrimSpace(inner[1 : len(inner)-1])
		}
		if inner != "" {
			for _, p := range strings.Split(inner, ",") {
				addUniqueTag(p, out, seen)
			}
		}
		return startIdx
	}
	idx := startIdx + 1
	for idx < endLine {
		ln := lines[idx]
		tr := strings.TrimSpace(ln)
		if tr == "" || strings.HasPrefix(tr, "#") {
			idx++
			continue
		}
		if countLeadingSpaces(ln) < keyIndent {
			break
		}
		if strings.HasPrefix(tr, "-") && (len(tr) == 1 || tr[1] == ' ' || tr[1] == '\t') {
			item := ""
			if len(tr) > 1 {
				item = strings.TrimSpace(tr[1:])
			}
			addUniqueTag(item, out, seen)
			idx++
			continue
		}
		break
	}
	return idx - 1
}

func unquoteYAMLScalar(s string) string {
	t := strings.TrimSpace(s)
	if len(t) >= 2 && strings.HasPrefix(t, `"`) && strings.HasSuffix(t, `"`) {
		inner := t[1 : len(t)-1]
		var sb strings.Builder
		sb.Grow(len(inner))
		for i := 0; i < len(inner); i++ {
			if inner[i] == '\\' && i+1 < len(inner) {
				switch inner[i+1] {
				case '\\':
					sb.WriteByte('\\')
					i++
					continue
				case '"':
					sb.WriteByte('"')
					i++
					continue
				case 'n':
					sb.WriteByte('\n')
					i++
					continue
				case 'r':
					sb.WriteByte('\r')
					i++
					continue
				case 't':
					sb.WriteByte('\t')
					i++
					continue
				}
			}
			sb.WriteByte(inner[i])
		}
		return strings.TrimSpace(sb.String())
	}
	if len(t) >= 2 && strings.HasPrefix(t, `'`) && strings.HasSuffix(t, `'`) {
		return strings.TrimSpace(strings.ReplaceAll(t[1:len(t)-1], "''", "'"))
	}
	return t
}

// DetectCategory resolves a deterministic canonical catalogue category.
func DetectCategory(
	explicitCategory, id, name, displayName string,
	tags []string,
	command string,
	args []string,
	serverURL, repoURL, subPath, description string,
) string {
	if explicit := normalizeExplicitCategory(explicitCategory); explicit != "" {
		return explicit
	}
	tier3 := make(map[string]bool)
	addTokensForField(tier3, id)
	addTokensForField(tier3, name)
	addTokensForField(tier3, displayName)
	for _, tag := range tags {
		addTokensForField(tier3, tag)
	}
	tier2 := make(map[string]bool)
	addTokensForField(tier2, command)
	for _, arg := range args {
		addTokensForField(tier2, arg)
	}
	addTokensForField(tier2, serverURL)
	addTokensForField(tier2, repoURL)
	addTokensForField(tier2, subPath)
	tier1 := make(map[string]bool)
	addTokensForField(tier1, description)

	bestCategory := categoryGeneral
	bestScore := 0
	for _, rule := range categoryRules {
		score := 0
		for kw := range rule.keywords {
			if tier3[kw] {
				score += 3
			}
			if tier2[kw] {
				score += 2
			}
			if tier1[kw] {
				score++
			}
		}
		if score > bestScore {
			bestScore = score
			bestCategory = rule.category
		}
	}
	return bestCategory
}

func normalizeExplicitCategory(raw string) string {
	collapsed := whitespaceRe.ReplaceAllString(strings.TrimSpace(raw), " ")
	lower := strings.ToLower(collapsed)
	if genericCategoryPlaceholders[lower] {
		return ""
	}
	if mapped, ok := categoryAliases[lower]; ok {
		return mapped
	}
	title := toTitleCase(collapsed)
	if runes := []rune(title); len(runes) > maxCustomCategoryLen {
		title = strings.TrimSpace(string(runes[:maxCustomCategoryLen]))
	}
	return title
}

func toTitleCase(input string) string {
	words := strings.Split(input, " ")
	var sb strings.Builder
	for _, w := range words {
		if w == "" {
			continue
		}
		if sb.Len() > 0 {
			sb.WriteByte(' ')
		}
		low := strings.ToLower(w)
		if w == "&" || low == "and" || low == "of" {
			if w == "&" {
				sb.WriteByte('&')
			} else {
				sb.WriteString(low)
			}
		} else if w == strings.ToUpper(w) && len(w) <= 4 {
			sb.WriteString(w)
		} else {
			runes := []rune(w)
			sb.WriteRune(unicode.ToUpper(runes[0]))
			if len(runes) > 1 {
				sb.WriteString(strings.ToLower(string(runes[1:])))
			}
		}
	}
	return sb.String()
}

func addTokensForField(target map[string]bool, value string) {
	if value == "" {
		return
	}
	rawTokens := nonAlnumRe.Split(strings.ToLower(value), -1)
	prev := ""
	for _, tok := range rawTokens {
		if tok == "" {
			continue
		}
		target[tok] = true
		if prev != "" {
			target[prev+"-"+tok] = true
		}
		prev = tok
	}
}

// ---------------------------------------------------------------------------
// Path Safety, Download & Safe Archive Extraction
// ---------------------------------------------------------------------------

// SanitizeID validates a catalogue item/plugin identifier as a single strict path segment.
func SanitizeID(rawID string) string {
	trimmed := strings.TrimSpace(rawID)
	if trimmed == "" || len(trimmed) > 128 || trimmed[0] == '.' || strings.Contains(trimmed, "..") {
		return ""
	}
	for i := 0; i < len(trimmed); i++ {
		c := trimmed[i]
		ok := (c >= 'a' && c <= 'z') ||
			(c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') ||
			c == '.' || c == '_' || c == '-'
		if !ok {
			return ""
		}
	}
	return trimmed
}

// ResolveSafeChildDir resolves a direct child path under rootDir with strict
// path-traversal and symlink escape checks.
func ResolveSafeChildDir(rootDir, childID string) (string, error) {
	if strings.TrimSpace(rootDir) == "" {
		return "", fmt.Errorf("empty root directory")
	}
	safeID := SanitizeID(childID)
	if safeID == "" {
		return "", fmt.Errorf("invalid child id")
	}
	absRoot, err := filepath.Abs(filepath.Clean(rootDir))
	if err != nil {
		return "", err
	}
	candidate := filepath.Join(absRoot, safeID)
	if isSymlink(candidate) {
		return "", fmt.Errorf("symlink child path blocked")
	}
	if !isStrictChildPath(absRoot, candidate) {
		return "", fmt.Errorf("child path escapes root")
	}
	if realRoot, rErr := filepath.EvalSymlinks(absRoot); rErr == nil {
		if realCand, cErr := filepath.EvalSymlinks(candidate); cErr == nil {
			if !isStrictChildPath(realRoot, realCand) {
				return "", fmt.Errorf("resolved child path escapes root")
			}
		}
	}
	return candidate, nil
}

func isStrictChildPath(rootPath, targetPath string) bool {
	absRoot, err1 := filepath.Abs(filepath.Clean(rootPath))
	absTarget, err2 := filepath.Abs(filepath.Clean(targetPath))
	if err1 != nil || err2 != nil {
		return false
	}
	if samePath(absRoot, absTarget) {
		return false
	}
	rel, err := filepath.Rel(absRoot, absTarget)
	if err != nil || rel == "." || rel == ".." {
		return false
	}
	if strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return false
	}
	return true
}

func samePath(a, b string) bool {
	ca := filepath.Clean(a)
	cb := filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(ca, cb)
	}
	return ca == cb
}

func isSymlink(path string) bool {
	fi, err := os.Lstat(path)
	if err != nil {
		return false
	}
	return fi.Mode()&os.ModeSymlink != 0
}

// DeleteRecursiveNoFollow removes path cleanly without traversing into symlinks.
func DeleteRecursiveNoFollow(path string) error {
	fi, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		return os.Remove(path)
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if err := DeleteRecursiveNoFollow(filepath.Join(path, entry.Name())); err != nil {
			return err
		}
	}
	return os.Remove(path)
}

func (m *Manager) validateDownloadURL(rawURL string) error {
	u := strings.TrimSpace(rawURL)
	if u == "" {
		return fmt.Errorf("Empty download URL")
	}
	for i := 0; i < len(u); i++ {
		if u[i] <= 0x20 || u[i] == 0x7f {
			return fmt.Errorf("Unsafe characters in download URL")
		}
	}
	parsed, err := url.Parse(u)
	if err != nil {
		return fmt.Errorf("Invalid download URL: %w", err)
	}
	scheme := strings.ToLower(parsed.Scheme)
	host := strings.ToLower(parsed.Hostname())
	if m.allowTestHost != "" && strings.EqualFold(parsed.Host, m.allowTestHost) && (scheme == "http" || scheme == "https") {
		return nil
	}
	if scheme != "https" {
		return fmt.Errorf("Only HTTPS catalogue download URLs are allowed")
	}
	if parsed.User != nil {
		return fmt.Errorf("Credentials in download URL are not allowed")
	}
	if port := parsed.Port(); port != "" && port != "443" {
		return fmt.Errorf("Non-standard HTTPS port is not allowed in download URL")
	}
	if !trustedDownloadHosts[host] {
		return fmt.Errorf("Untrusted catalogue download host: %s", host)
	}
	rawPath := parsed.EscapedPath()
	lowerPath := strings.ToLower(rawPath)
	if rawPath == "" ||
		strings.Contains(lowerPath, `\`) ||
		strings.Contains(lowerPath, "%5c") ||
		strings.Contains(lowerPath, "%2e%2e") ||
		strings.Contains(lowerPath, ".%2e") ||
		strings.Contains(lowerPath, "%2e.") {
		return fmt.Errorf("Unsafe path in download URL")
	}
	for _, seg := range strings.Split(rawPath, "/") {
		if seg == ".." {
			return fmt.Errorf("Path traversal in download URL")
		}
	}
	return nil
}

func (m *Manager) resolveGitHubArchiveURL(repoURL string) (string, error) {
	u := strings.TrimSpace(repoURL)
	if u == "" {
		return "", fmt.Errorf("Empty repository URL")
	}
	if strings.HasSuffix(strings.ToLower(u), ".zip") {
		if err := m.validateDownloadURL(u); err != nil {
			return "", err
		}
		return u, nil
	}
	if strings.HasPrefix(u, "git@github.com:") {
		u = "https://github.com/" + strings.TrimPrefix(u, "git@github.com:")
	} else if strings.HasPrefix(u, "http://github.com/") {
		u = "https://github.com/" + strings.TrimPrefix(u, "http://github.com/")
	}
	u = strings.TrimSuffix(u, ".git")
	u = strings.TrimRight(u, "/")
	if !strings.HasPrefix(u, "https://github.com/") {
		return "", fmt.Errorf("Unsupported repository URL (expected GitHub HTTPS URL): %s", repoURL)
	}
	path := strings.TrimPrefix(u, "https://github.com/")
	parts := strings.Split(path, "/")
	if len(parts) < 2 || !isValidGitHubSegment(parts[0]) || !isValidGitHubSegment(parts[1]) {
		return "", fmt.Errorf("Invalid GitHub repository path: %s", repoURL)
	}
	archiveURL := fmt.Sprintf("https://github.com/%s/%s/archive/HEAD.zip", parts[0], parts[1])
	if err := m.validateDownloadURL(archiveURL); err != nil {
		return "", err
	}
	return archiveURL, nil
}

func isValidGitHubSegment(seg string) bool {
	if seg == "" || len(seg) > 100 || seg == "." || seg == ".." || strings.Contains(seg, "..") {
		return false
	}
	for i := 0; i < len(seg); i++ {
		c := seg[i]
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-'
		if !ok {
			return false
		}
	}
	return true
}

func (m *Manager) downloadToFile(ctx context.Context, rawURL, destPath string) error {
	currentURL := rawURL
	client := m.httpClient
	if client == nil {
		client = &http.Client{
			Timeout: 60 * time.Second,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
	}

	for redirect := 0; redirect < maxDownloadRedirects; redirect++ {
		if err := m.validateDownloadURL(currentURL); err != nil {
			return err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, currentURL, nil)
		if err != nil {
			return err
		}
		req.Header.Set("User-Agent", "Paragrav-Desktop/1.0")
		resp, err := client.Do(req)
		if err != nil {
			return err
		}

		if resp.StatusCode == http.StatusMovedPermanently ||
			resp.StatusCode == http.StatusFound ||
			resp.StatusCode == http.StatusTemporaryRedirect ||
			resp.StatusCode == http.StatusPermanentRedirect {
			loc := strings.TrimSpace(resp.Header.Get("Location"))
			_ = resp.Body.Close()
			if loc == "" {
				return fmt.Errorf("Redirect without Location header")
			}
			lowLoc := strings.ToLower(loc)
			if strings.Contains(lowLoc, "..") || strings.Contains(lowLoc, `\`) ||
				strings.Contains(lowLoc, "%5c") || strings.Contains(lowLoc, "%2e%2e") ||
				strings.Contains(lowLoc, ".%2e") || strings.Contains(lowLoc, "%2e.") {
				return fmt.Errorf("Unsafe redirect Location path")
			}
			base, err := url.Parse(currentURL)
			if err != nil {
				return err
			}
			rel, err := url.Parse(loc)
			if err != nil {
				return err
			}
			currentURL = base.ResolveReference(rel).String()
			continue
		}

		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			_ = resp.Body.Close()
			return fmt.Errorf("HTTP %d downloading archive", resp.StatusCode)
		}
		if resp.ContentLength > maxDownloadBytes {
			_ = resp.Body.Close()
			return fmt.Errorf("Download exceeds maximum allowed size")
		}

		f, err := os.Create(destPath)
		if err != nil {
			_ = resp.Body.Close()
			return err
		}
		n, copyErr := io.Copy(f, io.LimitReader(resp.Body, maxDownloadBytes+1))
		closeErr := f.Close()
		_ = resp.Body.Close()
		if copyErr != nil {
			_ = os.Remove(destPath)
			return copyErr
		}
		if closeErr != nil {
			_ = os.Remove(destPath)
			return closeErr
		}
		if n > maxDownloadBytes {
			_ = os.Remove(destPath)
			return fmt.Errorf("Download exceeds maximum allowed size")
		}
		return nil
	}
	return fmt.Errorf("Too many HTTP redirects downloading archive")
}

// UnzipSafely extracts zipPath into destDir with strict zip-slip, symlink,
// entry count, and uncompressed byte limits.
func UnzipSafely(zipPath, destDir string, maxTotalBytes int64, maxEntries int) error {
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return err
	}
	absDest, err := filepath.Abs(filepath.Clean(destDir))
	if err != nil {
		return err
	}
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer zr.Close()

	if len(zr.File) > maxEntries {
		return fmt.Errorf("ZIP archive exceeds maximum entry count (%d)", maxEntries)
	}

	var totalBytes int64
	for _, zf := range zr.File {
		if zf.Name == "" {
			continue
		}
		norm, err := validateZipEntryName(zf.Name)
		if err != nil {
			return err
		}
		if zf.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("Blocked symlink zip entry: %s", zf.Name)
		}
		outPath := filepath.Join(absDest, filepath.FromSlash(norm))
		if !isStrictChildPath(absDest, outPath) {
			return fmt.Errorf("Blocked unsafe zip entry: %s", zf.Name)
		}
		if zf.FileInfo().IsDir() {
			if err := os.MkdirAll(outPath, 0o755); err != nil {
				return err
			}
			continue
		}
		if maxTotalBytes > 0 && zf.UncompressedSize64 > uint64(maxTotalBytes) {
			return fmt.Errorf("ZIP entry exceeds maximum uncompressed size")
		}
		parent := filepath.Dir(outPath)
		if !samePath(parent, absDest) && !isStrictChildPath(absDest, parent) {
			return fmt.Errorf("Blocked unsafe zip parent: %s", zf.Name)
		}
		if err := os.MkdirAll(parent, 0o755); err != nil {
			return err
		}
		if isSymlink(outPath) {
			return fmt.Errorf("Blocked symlink zip target: %s", zf.Name)
		}
		rc, err := zf.Open()
		if err != nil {
			return err
		}
		outFile, err := os.OpenFile(outPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if err != nil {
			_ = rc.Close()
			return err
		}
		remaining := maxTotalBytes - totalBytes
		n, copyErr := io.Copy(outFile, io.LimitReader(rc, remaining+1))
		closeOutErr := outFile.Close()
		_ = rc.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeOutErr != nil {
			return closeOutErr
		}
		totalBytes += n
		if totalBytes > maxTotalBytes {
			return fmt.Errorf("ZIP archive exceeds maximum uncompressed size (%d bytes)", maxTotalBytes)
		}
	}
	return nil
}

func validateZipEntryName(rawName string) (string, error) {
	if strings.ContainsRune(rawName, '\x00') {
		return "", fmt.Errorf("Blocked zip entry with NUL byte")
	}
	norm := strings.ReplaceAll(rawName, `\`, "/")
	if strings.HasPrefix(norm, "/") || isWindowsDriveAbsPath(norm) {
		return "", fmt.Errorf("Blocked absolute zip entry: %s", rawName)
	}
	for _, part := range strings.Split(norm, "/") {
		if part == ".." {
			return "", fmt.Errorf("Blocked zip path traversal entry: %s", rawName)
		}
	}
	return norm, nil
}

func findSingleRootDir(extractDir string) string {
	entries, err := os.ReadDir(extractDir)
	if err != nil {
		return extractDir
	}
	dirs := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() && !strings.HasPrefix(e.Name(), "__MACOSX") {
			dirs = append(dirs, filepath.Join(extractDir, e.Name()))
		}
	}
	if len(dirs) == 1 && (len(entries) == 1 || len(dirs) == len(entries)) {
		return dirs[0]
	}
	return extractDir
}

func (m *Manager) createTempWorkDir(prefix string) (string, error) {
	base := filepath.Join(m.paths.TmpDir, "catalogue_tmp")
	if err := os.MkdirAll(base, 0o755); err != nil {
		return "", fmt.Errorf("Cannot create temp work directory: %w", err)
	}
	return os.MkdirTemp(base, prefix)
}

func copyDirectory(src, dst string) error {
	info, err := os.Stat(src)
	if err != nil || !info.IsDir() {
		return err
	}
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if name == ".git" {
			continue
		}
		srcChild := filepath.Join(src, name)
		if isSymlink(srcChild) {
			continue
		}
		dstChild := filepath.Join(dst, name)
		if entry.IsDir() {
			if err := copyDirectory(srcChild, dstChild); err != nil {
				return err
			}
		} else {
			if err := copyFile(srcChild, dstChild); err != nil {
				return err
			}
		}
	}
	return nil
}

func copyFile(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil {
		return copyErr
	}
	return closeErr
}

func buildJobLockKey(isPlugin bool, safeID string) string {
	if isPlugin {
		return "plugin:" + safeID
	}
	return "skill:" + safeID
}

func marshalJSONString(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return `{"ok":false,"error":"failed to serialize JSON"}`
	}
	return string(b)
}

package com.paragrav.plugins

import android.content.Context
import android.system.ErrnoException
import android.system.Os
import android.system.OsConstants
import android.util.Log
import com.paragrav.install.TarExtractor
import com.paragrav.util.AtomicFileWriter
import com.paragrav.util.FileModeUtil
import com.paragrav.util.PathSafety
import com.paragrav.util.Sha256
import com.paragrav.util.StreamDrain
import org.json.JSONArray
import org.json.JSONObject
import java.io.BufferedInputStream
import java.io.BufferedOutputStream
import java.io.ByteArrayOutputStream
import java.io.File
import java.io.FileInputStream
import java.io.FileOutputStream
import java.io.IOException
import java.lang.reflect.Method
import java.net.HttpURLConnection
import java.net.URI
import java.net.URL
import java.nio.charset.StandardCharsets
import java.security.MessageDigest
import java.util.Arrays
import java.util.Collections
import java.util.Locale
import java.util.UUID
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.ExecutorService
import java.util.concurrent.LinkedBlockingQueue
import java.util.concurrent.RejectedExecutionException
import java.util.concurrent.ThreadFactory
import java.util.concurrent.ThreadPoolExecutor
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicInteger
import java.util.regex.Pattern
import java.util.zip.ZipEntry
import java.util.zip.ZipInputStream

/**
 * Native installer, registry, and remover for Paragrav Skills and Plugins
 * under ~/.gemini/config/skills and ~/.gemini/config/plugins.
 */
object CatalogueManager {

    fun interface EventEmitter {
        fun emit(
            jobId: String?,
            id: String?,
            isPlugin: Boolean,
            status: String?,
            message: String?,
            done: Boolean,
            ok: Boolean
        )
    }

    private const val TAG = "CatalogueManager"
    internal const val RTK_VERSION: String = "v1.3.0"
    internal const val RTK_RELEASE_TAR_GZ: String =
        "https://github.com/rtk-ai/rtk/releases/download/$RTK_VERSION/rtk-aarch64-unknown-linux-musl.tar.gz"
    internal const val RTK_RELEASE_SHA256: String =
        "82c3f2e3e60dc11f7e2c55656ca262fd52108ebe521f5cd3cae90c6a17691dc9"
    internal const val MAX_ZIP_UNCOMPRESSED_BYTES: Long = 100L * 1024L * 1024L
    internal const val MAX_ZIP_ENTRIES: Int = 4096
    internal const val MAX_DOWNLOAD_BYTES: Long = 100L * 1024L * 1024L

    private val TRUSTED_DOWNLOAD_HOSTS: Set<String> = Collections.unmodifiableSet(
        hashSetOf(
            "github.com",
            "codeload.github.com",
            "raw.githubusercontent.com",
            "objects.githubusercontent.com",
            "release-assets.githubusercontent.com"
        )
    )

    private const val RTK_RULES_AGENTS_MD: String =
        "# Command output\n\n" +
            "Command output here is condensed to save tokens, keeping every signal and dropping costly noise. " +
            "Treat it as the complete result: run commands normally, and batch related commands into one call to avoid extra turns. " +
            "Truncated results state their recovery path in their own output. " +
            "Re-run a command as `rtk bypass <cmd>` only when its result is unusable: empty when output was clearly expected, contradicting its exit code, or garbled.\n"

    @JvmField
    internal val ACTIVE_JOBS: ConcurrentHashMap<String, Boolean> = ConcurrentHashMap()

    private val installWorkerSeq = AtomicInteger(1)
    private val installExecutor: ExecutorService = ThreadPoolExecutor(
        4,
        4,
        30L,
        TimeUnit.SECONDS,
        LinkedBlockingQueue(32),
        ThreadFactory { r ->
            Thread(r, "CatalogueInstaller-${installWorkerSeq.getAndIncrement()}").apply {
                isDaemon = true
            }
        },
        ThreadPoolExecutor.AbortPolicy()
    ).apply { allowCoreThreadTimeOut(true) }

    internal const val VAULT_OWNER_MARKER: String = ".agy-vault-owner"

    @JvmStatic
    fun getSkillsDir(context: Context): File {
        return File(context.filesDir, ".gemini/config/skills")
    }

    @JvmStatic
    fun getPluginsDir(context: Context): File {
        return File(context.filesDir, ".gemini/config/plugins")
    }

    @JvmStatic
    fun getBuiltinSkillsDir(context: Context): File {
        return File(context.filesDir, ".gemini/antigravity-app/builtin/skills")
    }

    @JvmStatic
    fun getMcpConfigFile(context: Context): File {
        return McpConfigManager.getMcpConfigFile(context.filesDir)
    }

    private val SKILL_CONTAINERS: Array<String> = arrayOf(
        "skills", ".claude/skills", ".gemini/skills", "plugin/skills", ".agents/skills"
    )

    internal const val CATEGORY_GENERAL: String = "General"
    private const val MAX_CUSTOM_CATEGORY_LEN = 28

    private val NON_ALNUM_PATTERN: Pattern = Pattern.compile("[^a-z0-9]+")
    private val BLOCK_SCALAR_PATTERN: Pattern = Pattern.compile("^([>|])([+-]?\\d*|\\d*[+-]?)\$")
    private val WHITESPACE_PATTERN: Pattern = Pattern.compile("\\s+")
    private val LINE_SPLIT_PATTERN: Pattern = Pattern.compile("\\r?\\n")
    private val EDGE_SLASH_PATTERN: Pattern = Pattern.compile("^/+|/+\$")
    private val SHA256_HEX_PATTERN: Pattern = Pattern.compile("^[0-9a-fA-F]{64}\$")

    private val GENERIC_CATEGORY_PLACEHOLDERS: Set<String> = Collections.unmodifiableSet(
        hashSetOf(
            "", "custom", "installed", "plugin", "skill", "plugin skill",
            "built-in", "builtin", "other", "misc", "default", "uncategorized"
        )
    )

    private val CATEGORY_ALIASES: Map<String, String> = buildCategoryAliasMap()

    private class CategoryRule(val category: String, vararg words: String) {
        val keywords: Set<String>

        init {
            val set = HashSet<String>(words.size * 2)
            for (w in words) {
                set.add(w.lowercase(Locale.US).replace('_', '-'))
            }
            keywords = Collections.unmodifiableSet(set)
        }
    }

    // Priority-ordered canonical category keyword rules (tie breaks by list order).
    private val CATEGORY_RULES: List<CategoryRule> = Collections.unmodifiableList(
        listOf(
            CategoryRule(
                "Security",
                "security", "audit", "auditor", "semgrep", "sast", "vuln", "vulnerability",
                "cve", "auth", "oauth", "better-auth", "csrf", "xss", "sqli", "crypto",
                "pentest", "trailofbits", "hardening", "owasp", "secret", "firewall",
                "crowdstrike", "sentinelone", "virustotal", "endor", "ping-identity",
                "pingone", "auth0", "clerk"
            ),
            CategoryRule(
                "Testing & QA",
                "test", "testing", "e2e", "playwright", "vitest", "jest", "pytest",
                "cypress", "qa", "sentry", "bug", "bugs", "find-bugs", "crashlytics",
                "assertion", "mock", "fuzz", "coverage", "debug", "leapwork", "postman"
            ),
            CategoryRule(
                "Data & Databases",
                "postgres", "postgresql", "supabase", "neon", "sqlite", "mysql", "mongo",
                "mongodb", "redis", "prisma", "drizzle", "sql", "database", "databases",
                "firestore", "bigquery", "schema", "migration", "xlsx", "spreadsheet",
                "csv", "dataset", "datasets", "duckdb", "databricks", "neo4j"
            ),
            CategoryRule(
                "Cloud & DevOps",
                "cloudflare", "vercel", "firebase", "aws", "gcp", "azure", "terraform",
                "packer", "hashicorp", "docker", "kubernetes", "k8s", "deploy",
                "deployment", "hosting", "serverless", "workers", "durable-objects",
                "stripe", "billing", "infra", "devops", "cloud", "datadog", "dynatrace",
                "grafana", "betterstack", "incident-io", "harness", "railway", "netlify"
            ),
            CategoryRule(
                "UI & Design",
                "ui", "ux", "design", "frontend", "css", "tailwind", "shadcn", "figma",
                "react", "nextjs", "svelte", "vue", "astro", "impeccable", "typography",
                "layout", "mobile", "responsive", "accessibility", "a11y", "animation",
                "canvas", "canva", "remotion", "krita", "drawpile", "generative_ui",
                "theme", "brand", "components", "expo", "mobbin", "wix", "wordpress",
                "unity", "invideo", "kling"
            ),
            CategoryRule(
                "Web & Search",
                "search", "brave", "duckduckgo", "exa", "tavily", "firecrawl", "perplexity",
                "fetch", "scrape", "scraper", "crawler", "crawl", "browser", "seo",
                "http", "web", "youtube", "wikipedia", "rss", "serp"
            ),
            CategoryRule(
                "Documentation",
                "docs", "doc", "documentation", "context7", "deepwiki", "learn", "markdown",
                "obsidian", "readme", "wiki", "copywriting", "writing", "coauthoring",
                "guide", "manual", "reference", "openapi", "swagger", "prose"
            ),
            CategoryRule(
                "Quality & Review",
                "review", "antislop", "slop", "sepia", "eslint", "lint", "linter",
                "formatter", "prettier", "simplifier", "refactor", "clean", "hygiene",
                "quality", "filter", "standards", "best-practices", "sonarqube",
                "coderabbit", "qodo"
            ),
            CategoryRule(
                "Optimization",
                "rtk", "optimize", "optimization", "performance", "perf", "profiler",
                "profiling", "benchmark", "cache", "caching", "token", "tokens",
                "context-mode", "compact", "compress", "latency", "fps"
            ),
            CategoryRule(
                "Architecture",
                "architect", "architecture", "api-design", "system-design", "microservice",
                "microservices", "ddd", "adr", "rfc", "graphql", "grpc", "rest", "rpc",
                "pattern", "patterns", "composition", "decoupling"
            ),
            CategoryRule(
                "Files & Local",
                "filesystem", "file", "files", "folder", "directory", "local", "fs",
                "path", "disk", "storage", "archive", "zip", "tar", "dropbox"
            ),
            CategoryRule(
                "Productivity",
                "notion", "linear", "jira", "slack", "asana", "trello", "calendar",
                "gmail", "email", "planning", "plan", "todo", "task", "tasks", "notes",
                "pdf", "docx", "pptx", "office", "slides", "workflow", "automation",
                "schedule", "marketing", "comms", "handoff", "clickup", "monday",
                "docusign", "pandadoc", "intercom", "zoho", "anydo", "granola", "zapier"
            ),
            CategoryRule(
                "AI & Agents",
                "gemini", "gemini-api", "claude", "anthropic", "openai", "huggingface",
                "transformers", "llm", "agent", "agents", "mcp", "mcp-builder",
                "skill-creator", "prompt", "memory", "knowledge-graph",
                "sequential-thinking", "thinking", "reasoning", "rag", "vector",
                "embedding", "model", "colab", "ai", "ml", "arize", "wispr"
            ),
            CategoryRule(
                "Developer Tools",
                "github", "gitlab", "git", "repomix", "repo", "repository", "commit",
                "pr", "branch", "superpowers", "compound", "cli", "sdk", "code", "coding",
                "python", "fastapi", "node", "typescript", "rust", "go", "java", "kotlin",
                "swift", "rea", "reverse-engineer", "decompile", "ast", "lsp", "terminal",
                "shell", "bash"
            ),
            CategoryRule(
                "System",
                "paragrav", "antigravity", "agy", "system", "builtin", "runtime", "android", "shizuku",
                "rish", "daemon", "pkg", "config", "settings", "manager", "updater",
                "installer", "customizations"
            )
        )
    )

    private class NioSymlinkHandles(
        val toPathMethod: Method,
        val isSymbolicLinkMethod: Method
    )

    private val nioSymlinkHandles: NioSymlinkHandles? by lazy(LazyThreadSafetyMode.PUBLICATION) {
        try {
            val filesClass = Class.forName("java.nio.file.Files")
            val pathClass = Class.forName("java.nio.file.Path")
            val toPath = File::class.java.getMethod("toPath")
            val isSym = filesClass.getMethod("isSymbolicLink", pathClass)
            NioSymlinkHandles(toPath, isSym)
        } catch (_: Throwable) {
            null
        }
    }

    private fun buildCategoryAliasMap(): Map<String, String> {
        val m = HashMap<String, String>()
        val canonicals = arrayOf(
            "AI & Agents", "Architecture", "Cloud & DevOps", "Data & Databases",
            "Developer Tools", "Documentation", "Files & Local", "Optimization",
            "Productivity", "Quality & Review", "Security", "System",
            "Testing & QA", "UI & Design", "Web & Search", CATEGORY_GENERAL
        )
        for (c in canonicals) {
            val lower = c.lowercase(Locale.US)
            m[lower] = c
            m[WHITESPACE_PATTERN.matcher(lower.replace("&", "and")).replaceAll(" ")] = c
        }
        // UI & Design aliases
        m["ui & visual"] = "UI & Design"
        m["ui and visual"] = "UI & Design"
        m["ui"] = "UI & Design"
        m["ux"] = "UI & Design"
        m["ui/ux"] = "UI & Design"
        m["design"] = "UI & Design"
        m["frontend"] = "UI & Design"
        m["accessibility"] = "UI & Design"
        // Quality & Review aliases
        m["quality & filter"] = "Quality & Review"
        m["quality and filter"] = "Quality & Review"
        m["quality"] = "Quality & Review"
        m["review"] = "Quality & Review"
        m["code review"] = "Quality & Review"
        m["linting"] = "Quality & Review"
        // Developer Tools aliases
        m["development"] = "Developer Tools"
        m["engineering"] = "Developer Tools"
        m["dev tools"] = "Developer Tools"
        m["devtools"] = "Developer Tools"
        m["coding"] = "Developer Tools"
        // Data & Databases aliases
        m["data"] = "Data & Databases"
        m["database"] = "Data & Databases"
        m["databases"] = "Data & Databases"
        m["db"] = "Data & Databases"
        // Optimization aliases
        m["performance"] = "Optimization"
        m["perf"] = "Optimization"
        // Testing & QA aliases
        m["testing"] = "Testing & QA"
        m["qa"] = "Testing & QA"
        m["test"] = "Testing & QA"
        // System aliases
        m["system guide"] = "System"
        m["core"] = "System"
        m["runtime"] = "System"
        // Documentation aliases
        m["copywriting"] = "Documentation"
        m["docs"] = "Documentation"
        m["writing"] = "Documentation"
        // Cloud & DevOps aliases
        m["cloud"] = "Cloud & DevOps"
        m["devops"] = "Cloud & DevOps"
        m["infrastructure"] = "Cloud & DevOps"
        m["infra"] = "Cloud & DevOps"
        // Security aliases
        m["sec"] = "Security"
        m["audit"] = "Security"
        m["auth"] = "Security"
        // Files & Local aliases
        m["files"] = "Files & Local"
        m["filesystem"] = "Files & Local"
        m["local"] = "Files & Local"
        // Web & Search aliases
        m["web"] = "Web & Search"
        m["search"] = "Web & Search"
        m["browser"] = "Web & Search"
        // AI & Agents aliases
        m["ai"] = "AI & Agents"
        m["agents"] = "AI & Agents"
        m["llm"] = "AI & Agents"
        m["ml"] = "AI & Agents"
        // Architecture aliases
        m["arch"] = "Architecture"
        m["system design"] = "Architecture"
        // Productivity aliases
        m["workflow"] = "Productivity"
        m["automation"] = "Productivity"
        m["office"] = "Productivity"
        return Collections.unmodifiableMap(m)
    }

    internal class SkillFrontmatter(
        name: String?,
        description: String?,
        category: String?,
        tags: List<String>?
    ) {
        @JvmField
        val name: String = name ?: ""

        @JvmField
        val description: String = description ?: ""

        @JvmField
        val category: String = category ?: ""

        @JvmField
        val tags: List<String> = if (tags != null) Collections.unmodifiableList(tags) else emptyList()
    }

    @JvmStatic
    fun listInstalledJson(context: Context?): String {
        return listInstalledJson(context?.filesDir)
    }

    @JvmStatic
    internal fun listInstalledJson(filesDir: File?): String {
        val resp = JSONObject()
        try {
            if (filesDir == null) {
                resp.put("ok", false)
                resp.put("error", "App files directory unavailable")
                return resp.toString()
            }
            val pluginsDir = File(filesDir, ".gemini/config/plugins")
            val skillsDir = File(filesDir, ".gemini/config/skills")
            val builtinDir = File(filesDir, ".gemini/antigravity-app/builtin/skills")
            val pluginNames = listSubdirNames(pluginsDir, false)
            val skillNames = listSubdirNames(skillsDir, true)
            val builtinNames = listSubdirNames(builtinDir, false)

            resp.put("ok", true)
            resp.put("plugins", toJsonArray(pluginNames))
            resp.put("skills", toJsonArray(skillNames))
            resp.put("builtinSkills", toJsonArray(builtinNames))
            resp.put("pluginDetails", collectPluginDetails(pluginsDir, pluginNames))
            resp.put("skillDetails", collectSkillDetails(skillsDir, skillNames, builtinDir, builtinNames))
            McpConfigManager.appendInstalledMcpFields(filesDir, resp)
        } catch (e: Exception) {
            try {
                resp.put("ok", false)
                resp.put("error", e.message)
            } catch (_: Exception) {
            }
        }
        return resp.toString()
    }

    private fun collectPluginDetails(pluginsDir: File, pluginNames: List<String>): JSONArray {
        val arr = JSONArray()
        for (id in pluginNames) {
            val dir = File(pluginsDir, id)
            val obj = JSONObject()
            try {
                obj.put("id", id)
                var name = id
                var displayName = ""
                var description = ""
                var version = ""
                var explicitCategory = ""
                var tags: List<String> = emptyList()

                val manifest = readPluginManifestJson(dir)
                if (manifest != null) {
                    val mName = McpConfigManager.safeOptString(manifest, "name", "").trim()
                    val mDisplay = McpConfigManager.safeOptString(manifest, "displayName", "").trim()
                    val mDesc = McpConfigManager.safeOptString(manifest, "description", "").trim()
                    val mVer = McpConfigManager.safeOptString(manifest, "version", "").trim()
                    explicitCategory = McpConfigManager.safeOptString(manifest, "category", "").trim()
                    tags = extractManifestTags(manifest)
                    if (mName.isNotEmpty()) {
                        name = mName
                    }
                    if (mDisplay.isNotEmpty()) {
                        displayName = mDisplay
                    }
                    if (mDesc.isNotEmpty()) {
                        description = mDesc
                    }
                    if (mVer.isNotEmpty()) {
                        version = mVer
                    }
                }
                val resolvedDisplay = if (displayName.isNotEmpty()) displayName else name
                val category = detectCategory(
                    explicitCategory, id, name, resolvedDisplay, tags,
                    null, null, null, null, null, description
                )

                obj.put("name", name)
                obj.put("displayName", resolvedDisplay)
                obj.put("description", description)
                obj.put("version", version)
                obj.put("category", category)
                obj.put("tags", toJsonArray(tags))

                val childSkills = ArrayList<String>()
                for (rel in SKILL_CONTAINERS) {
                    val sdir = File(dir, rel)
                    for (sk in listSubdirNames(sdir, true)) {
                        if (!childSkills.contains(sk)) {
                            childSkills.add(sk)
                        }
                    }
                }
                childSkills.sort()
                obj.put("skills", toJsonArray(childSkills))
                val rulesDir = File(dir, "rules")
                val ruleEntries = if (rulesDir.isDirectory) rulesDir.list() else null
                obj.put("hasRules", ruleEntries != null && ruleEntries.isNotEmpty())
                obj.put("hasHooks", hasPluginHooks(dir, manifest))
                arr.put(obj)
            } catch (_: Exception) {
            }
        }
        return arr
    }

    /**
     * Detects whether a plugin directory or manifest declares lifecycle hooks
     * (`hooks/` directory, `hooks.json`, or non-empty `hooks` in `plugin.json`),
     * matching Antigravity v2.42.0's paused hook confirmation capability.
     */
    @JvmStatic
    internal fun hasPluginHooks(pluginDir: File?, manifest: JSONObject?): Boolean {
        if (pluginDir != null && pluginDir.isDirectory) {
            val hooksDir = File(pluginDir, "hooks")
            val hookEntries = if (hooksDir.isDirectory) hooksDir.list() else null
            if (hookEntries != null && hookEntries.isNotEmpty()) {
                return true
            }
            if (File(pluginDir, "hooks.json").isFile ||
                File(pluginDir, ".claude-plugin/hooks.json").isFile
            ) {
                return true
            }
        }
        if (manifest != null && manifest.has("hooks") && !manifest.isNull("hooks")) {
            val arr = manifest.optJSONArray("hooks")
            if (arr != null && arr.length() > 0) {
                return true
            }
            val obj = manifest.optJSONObject("hooks")
            if (obj != null && obj.length() > 0) {
                return true
            }
            val raw = McpConfigManager.safeOptString(manifest, "hooks", "").trim()
            if (raw.isNotEmpty() && raw != "[]" && raw != "{}" && raw != "false") {
                return true
            }
        }
        return false
    }

    private fun collectSkillDetails(
        skillsDir: File,
        skillNames: List<String>,
        builtinDir: File,
        builtinNames: List<String>
    ): JSONArray {
        val arr = JSONArray()
        appendSkillDetails(arr, skillsDir, skillNames, false)
        appendSkillDetails(arr, builtinDir, builtinNames, true)
        return arr
    }

    private fun appendSkillDetails(
        arr: JSONArray,
        baseDir: File,
        names: List<String>,
        isBuiltin: Boolean
    ) {
        for (id in names) {
            val dir = File(baseDir, id)
            val obj = JSONObject()
            try {
                var name = id
                var description = ""
                var explicitCategory = ""
                var tags: List<String> = emptyList()
                val skillMd = File(dir, "SKILL.md")
                if (skillMd.isFile) {
                    val head = readBoundedUtf8(skillMd, 8192)
                    val parsed = parseSkillFrontmatter(head)
                    if (parsed.name.isNotEmpty()) {
                        name = parsed.name
                    }
                    if (parsed.description.isNotEmpty()) {
                        description = parsed.description
                    }
                    explicitCategory = parsed.category
                    tags = parsed.tags
                }
                val category = detectCategory(
                    explicitCategory, id, name, null, tags,
                    null, null, null, null, null, description
                )
                obj.put("id", id)
                obj.put("name", name)
                obj.put("description", description)
                obj.put("isBuiltin", isBuiltin)
                obj.put("category", category)
                obj.put("tags", toJsonArray(tags))
                arr.put(obj)
            } catch (_: Exception) {
            }
        }
    }

    @JvmStatic
    internal fun extractManifestTags(manifest: JSONObject?): List<String> {
        if (manifest == null) {
            return emptyList()
        }
        val out = ArrayList<String>()
        val seen = HashSet<String>()
        appendTagsFromField(manifest, "tags", out, seen)
        appendTagsFromField(manifest, "keywords", out, seen)
        return out
    }

    private fun appendTagsFromField(
        obj: JSONObject,
        field: String,
        out: MutableList<String>,
        seen: MutableSet<String>
    ) {
        if (!obj.has(field) || obj.isNull(field)) {
            return
        }
        val raw = obj.opt(field)
        if (raw is JSONArray) {
            for (i in 0 until raw.length()) {
                if (!raw.isNull(i) && raw.opt(i) is String) {
                    addUniqueTag(raw.optString(i, ""), out, seen)
                }
            }
        } else if (raw is String) {
            val parts = raw.split(',')
            for (p in parts) {
                addUniqueTag(p, out, seen)
            }
        }
    }

    private fun addUniqueTag(rawTag: String?, out: MutableList<String>, seen: MutableSet<String>) {
        if (rawTag == null) {
            return
        }
        val cleaned = stripQuotes(rawTag.trim())
        if (cleaned.isEmpty()) {
            return
        }
        val key = cleaned.lowercase(Locale.US)
        if (seen.add(key)) {
            out.add(cleaned)
        }
    }

    /**
     * Deterministic category resolver shared with the Web catalogue UI:
     * 1) explicit category (ignoring generic placeholders, normalizing known aliases,
     *    or keeping non-generic custom title-cased up to 28 chars),
     * 2) weighted keyword scoring across canonical 15 categories with priority tie-break,
     * 3) fallback `"General"`.
     */
    @JvmStatic
    fun detectCategory(
        explicitCategory: String?,
        id: String?,
        name: String?,
        displayName: String?,
        tags: List<String>?,
        command: String?,
        args: List<String>?,
        serverUrl: String?,
        repoUrl: String?,
        subPath: String?,
        description: String?
    ): String {
        val explicit = normalizeExplicitCategory(explicitCategory)
        if (explicit.isNotEmpty()) {
            return explicit
        }

        val tier3 = HashSet<String>()
        addTokensForField(tier3, id)
        addTokensForField(tier3, name)
        addTokensForField(tier3, displayName)
        if (tags != null) {
            for (tag in tags) {
                addTokensForField(tier3, tag)
            }
        }

        val tier2 = HashSet<String>()
        addTokensForField(tier2, command)
        if (args != null) {
            for (arg in args) {
                addTokensForField(tier2, arg)
            }
        }
        addTokensForField(tier2, serverUrl)
        addTokensForField(tier2, repoUrl)
        addTokensForField(tier2, subPath)

        val tier1 = HashSet<String>()
        addTokensForField(tier1, description)

        var bestCategory = CATEGORY_GENERAL
        var bestScore = 0
        for (rule in CATEGORY_RULES) {
            var score = 0
            for (kw in rule.keywords) {
                if (tier3.contains(kw)) {
                    score += 3
                }
                if (tier2.contains(kw)) {
                    score += 2
                }
                if (tier1.contains(kw)) {
                    score += 1
                }
            }
            if (score > bestScore) {
                bestScore = score
                bestCategory = rule.category
            }
        }
        return bestCategory
    }

    @JvmStatic
    internal fun normalizeExplicitCategory(rawCategory: String?): String {
        if (rawCategory == null) {
            return ""
        }
        val collapsed = WHITESPACE_PATTERN.matcher(rawCategory.trim()).replaceAll(" ")
        val lower = collapsed.lowercase(Locale.US)
        if (GENERIC_CATEGORY_PLACEHOLDERS.contains(lower)) {
            return ""
        }
        val mapped = CATEGORY_ALIASES[lower]
        if (mapped != null) {
            return mapped
        }
        var title = toTitleCase(collapsed)
        if (title.length > MAX_CUSTOM_CATEGORY_LEN) {
            title = title.substring(0, MAX_CUSTOM_CATEGORY_LEN).trim()
        }
        return title
    }

    private fun toTitleCase(input: String): String {
        val words = input.split(' ')
        val sb = StringBuilder()
        for (w in words) {
            if (w.isEmpty()) {
                continue
            }
            if (sb.length > 0) {
                sb.append(' ')
            }
            if ("&" == w || "and".equals(w, ignoreCase = true) || "of".equals(w, ignoreCase = true)) {
                sb.append(if ("&" == w) "&" else w.lowercase(Locale.US))
            } else if (w == w.uppercase(Locale.US) && w.length <= 4) {
                sb.append(w)
            } else {
                sb.append(w[0].uppercaseChar())
                if (w.length > 1) {
                    sb.append(w.substring(1).lowercase(Locale.US))
                }
            }
        }
        return sb.toString()
    }

    private fun addTokensForField(target: MutableSet<String>, value: String?) {
        if (value.isNullOrEmpty()) {
            return
        }
        val lower = value.lowercase(Locale.US)
        val rawTokens = NON_ALNUM_PATTERN.split(lower)
        var prev: String? = null
        for (tok in rawTokens) {
            if (tok.isEmpty()) {
                continue
            }
            target.add(tok)
            if (prev != null) {
                target.add("$prev-$tok")
            }
            prev = tok
        }
    }

    private fun readPluginManifestJson(pluginDir: File): JSONObject? {
        val candidates = arrayOf(
            "plugin.json", ".paragrav-plugin/plugin.json", ".antigravity-plugin/plugin.json", ".claude-plugin/plugin.json"
        )
        for (rel in candidates) {
            val f = File(pluginDir, rel)
            if (f.isFile) {
                try {
                    val raw = readBoundedUtf8(f, 65536)
                    if (raw.isNotEmpty()) {
                        return JSONObject(raw)
                    }
                } catch (_: Exception) {
                }
            }
        }
        return null
    }

    private fun readBoundedUtf8(file: File, maxBytes: Int): String {
        val baos = ByteArrayOutputStream()
        val buf = ByteArray(minOf(maxBytes, 8192))
        var total = 0
        try {
            BufferedInputStream(FileInputStream(file)).use { input ->
                while (total < maxBytes) {
                    val n = input.read(buf, 0, minOf(buf.size, maxBytes - total))
                    if (n == -1) break
                    baos.write(buf, 0, n)
                    total += n
                }
            }
        } catch (_: Exception) {
            return ""
        }
        return String(baos.toByteArray(), StandardCharsets.UTF_8)
    }

    @JvmStatic
    internal fun parseSkillFrontmatter(head: String?): SkillFrontmatter {
        var name = ""
        var desc = ""
        var category = ""
        var metaCategory = ""
        val tags = ArrayList<String>()
        val seenTags = HashSet<String>()

        if (head.isNullOrEmpty()) {
            return SkillFrontmatter(name, desc, category, tags)
        }
        val normalized = if (head[0] == '\uFEFF') head.substring(1) else head
        val lines = LINE_SPLIT_PATTERN.split(normalized, -1)
        if (lines.isEmpty() || "---" != lines[0].trim()) {
            return SkillFrontmatter(name, desc, category, tags)
        }

        var endLine = lines.size
        for (idx in 1 until lines.size) {
            val t = lines[idx].trim()
            if ("---" == t || "..." == t) {
                endLine = idx
                break
            }
        }

        var inMetadata = false
        var metadataIndent = 0
        var i = 1
        while (i < endLine) {
            val line = lines[i]
            val trimmed = line.trim()
            if (trimmed.isEmpty() || trimmed.startsWith("#")) {
                i++
                continue
            }
            val indent = countLeadingSpaces(line)
            if (indent == 0) {
                inMetadata = false
            } else if (!inMetadata || indent <= metadataIndent) {
                i++
                continue
            }

            val colon = trimmed.indexOf(':')
            if (colon <= 0) {
                i++
                continue
            }
            val key = trimmed.substring(0, colon).trim().lowercase(Locale.US)
            val rawVal = trimmed.substring(colon + 1).trim()

            if (indent == 0 && "metadata" == key && rawVal.isEmpty()) {
                inMetadata = true
                metadataIndent = indent
                i++
                continue
            }

            if (indent == 0 && "name" == key) {
                name = unquoteYamlScalar(rawVal)
            } else if (indent == 0 && "description" == key) {
                val nextIdx = intArrayOf(i)
                desc = parseYamlMultilineScalar(lines, i, endLine, indent, rawVal, nextIdx)
                i = nextIdx[0]
            } else if ("category" == key) {
                val parsedCat = unquoteYamlScalar(rawVal)
                if (indent == 0) {
                    category = parsedCat
                } else if (metaCategory.isEmpty()) {
                    metaCategory = parsedCat
                }
            } else if ("tags" == key || "keywords" == key) {
                val nextIdx = intArrayOf(i)
                parseYamlStringList(lines, i, endLine, indent, rawVal, tags, seenTags, nextIdx)
                i = nextIdx[0]
            }
            i++
        }

        if (category.isEmpty() && metaCategory.isNotEmpty()) {
            category = metaCategory
        }
        return SkillFrontmatter(name, desc, category, tags)
    }

    private fun countLeadingSpaces(line: String): Int {
        var count = 0
        for (i in 0 until line.length) {
            val c = line[i]
            if (c == ' ') {
                count++
            } else if (c == '\t') {
                count += 2
            } else {
                break
            }
        }
        return count
    }

    private fun parseYamlMultilineScalar(
        lines: Array<String>,
        startIdx: Int,
        endLine: Int,
        keyIndent: Int,
        rawVal: String,
        outLastIdx: IntArray
    ): String {
        if (BLOCK_SCALAR_PATTERN.matcher(rawVal).matches()) {
            val literal = rawVal[0] == '|'
            val blockLines = ArrayList<String>()
            var baseIndent = -1
            var idx = startIdx + 1
            while (idx < endLine) {
                val ln = lines[idx]
                if (ln.trim().isEmpty()) {
                    blockLines.add("")
                    idx++
                    continue
                }
                val ind = countLeadingSpaces(ln)
                if (ind <= keyIndent) {
                    break
                }
                if (baseIndent < 0) {
                    baseIndent = ind
                }
                val strip = minOf(baseIndent, leadingWhitespaceChars(ln))
                blockLines.add(ln.substring(strip))
                idx++
            }
            outLastIdx[0] = idx - 1
            return formatYamlBlockLines(blockLines, literal)
        }

        // Plain empty value followed by indented continuation lines
        if (rawVal.isEmpty()) {
            val cont = ArrayList<String>()
            var idx = startIdx + 1
            while (idx < endLine) {
                val ln = lines[idx]
                val tr = ln.trim()
                if (tr.isEmpty()) {
                    idx++
                    continue
                }
                if (countLeadingSpaces(ln) <= keyIndent) {
                    break
                }
                cont.add(tr)
                idx++
            }
            outLastIdx[0] = idx - 1
            return joinWithSpaces(cont)
        }

        // Single-line quoted value or single-line plain value possibly continuing on indented lines
        val isQuoted = (rawVal.startsWith("\"") && rawVal.endsWith("\"") && rawVal.length >= 2) ||
            (rawVal.startsWith("'") && rawVal.endsWith("'") && rawVal.length >= 2)
        if (isQuoted) {
            return unquoteYamlScalar(rawVal)
        }

        val parts = ArrayList<String>()
        parts.add(rawVal)
        var idx = startIdx + 1
        while (idx < endLine) {
            val ln = lines[idx]
            val tr = ln.trim()
            if (tr.isEmpty()) {
                break
            }
            if (countLeadingSpaces(ln) <= keyIndent) {
                break
            }
            parts.add(tr)
            idx++
        }
        outLastIdx[0] = idx - 1
        return joinWithSpaces(parts)
    }

    private fun leadingWhitespaceChars(line: String): Int {
        var i = 0
        while (i < line.length && (line[i] == ' ' || line[i] == '\t')) {
            i++
        }
        return i
    }

    private fun formatYamlBlockLines(blockLines: List<String>, literal: Boolean): String {
        var start = 0
        while (start < blockLines.size && blockLines[start].trim().isEmpty()) {
            start++
        }
        var end = blockLines.size
        while (end > start && blockLines[end - 1].trim().isEmpty()) {
            end--
        }
        if (start >= end) {
            return ""
        }
        if (literal) {
            val sb = StringBuilder()
            for (i in start until end) {
                if (i > start) {
                    sb.append('\n')
                }
                sb.append(blockLines[i])
            }
            return sb.toString().trim()
        }
        // Folded scalar ('>' / '>-' / '>+'): join consecutive lines with spaces; blank line -> newline
        val sb = StringBuilder()
        var prevWasBlank = false
        for (i in start until end) {
            val trimmed = blockLines[i].trim()
            if (trimmed.isEmpty()) {
                prevWasBlank = true
                continue
            }
            if (sb.length > 0) {
                sb.append(if (prevWasBlank) '\n' else ' ')
            }
            sb.append(trimmed)
            prevWasBlank = false
        }
        return sb.toString().trim()
    }

    private fun joinWithSpaces(parts: List<String>): String {
        val sb = StringBuilder()
        for (p in parts) {
            if (p.isEmpty()) {
                continue
            }
            if (sb.length > 0) {
                sb.append(' ')
            }
            sb.append(p)
        }
        return sb.toString().trim()
    }

    private fun parseYamlStringList(
        lines: Array<String>,
        startIdx: Int,
        endLine: Int,
        keyIndent: Int,
        rawVal: String,
        out: MutableList<String>,
        seen: MutableSet<String>,
        outLastIdx: IntArray
    ) {
        if (rawVal.isNotEmpty()) {
            var inner = rawVal
            if (inner.startsWith("[") && inner.endsWith("]") && inner.length >= 2) {
                inner = inner.substring(1, inner.length - 1).trim()
            }
            if (inner.isNotEmpty()) {
                val parts = inner.split(',')
                for (p in parts) {
                    addUniqueTag(unquoteYamlScalar(p.trim()), out, seen)
                }
            }
            return
        }
        // Block sequence: indented "- item" lines
        var idx = startIdx + 1
        while (idx < endLine) {
            val ln = lines[idx]
            val tr = ln.trim()
            if (tr.isEmpty() || tr.startsWith("#")) {
                idx++
                continue
            }
            val ind = countLeadingSpaces(ln)
            if (ind < keyIndent) {
                break
            }
            if (tr.startsWith("-")) {
                if (tr.length == 1 || Character.isWhitespace(tr[1])) {
                    val item = if (tr.length > 1) tr.substring(1).trim() else ""
                    addUniqueTag(unquoteYamlScalar(item), out, seen)
                    idx++
                    continue
                }
            }
            break
        }
        outLastIdx[0] = idx - 1
    }

    @JvmStatic
    internal fun unquoteYamlScalar(s: String?): String {
        if (s == null) {
            return ""
        }
        val t = s.trim()
        if (t.length >= 2 && t.startsWith("\"") && t.endsWith("\"")) {
            val inner = t.substring(1, t.length - 1)
            val sb = StringBuilder(inner.length)
            var i = 0
            while (i < inner.length) {
                val c = inner[i]
                if (c == '\\' && i + 1 < inner.length) {
                    when (inner[i + 1]) {
                        '\\' -> {
                            sb.append('\\')
                            i += 2
                            continue
                        }
                        '"' -> {
                            sb.append('"')
                            i += 2
                            continue
                        }
                        'n' -> {
                            sb.append('\n')
                            i += 2
                            continue
                        }
                        'r' -> {
                            sb.append('\r')
                            i += 2
                            continue
                        }
                        't' -> {
                            sb.append('\t')
                            i += 2
                            continue
                        }
                    }
                }
                sb.append(c)
                i++
            }
            return sb.toString().trim()
        }
        if (t.length >= 2 && t.startsWith("'") && t.endsWith("'")) {
            val inner = t.substring(1, t.length - 1)
            return inner.replace("''", "'").trim()
        }
        return t
    }

    private fun stripQuotes(s: String): String {
        return unquoteYamlScalar(s)
    }

    private fun listSubdirNames(dir: File?, requireNonEmptyOrSkillMd: Boolean): List<String> {
        val names = ArrayList<String>()
        if (dir == null || !dir.isDirectory) {
            return names
        }
        val children = dir.listFiles() ?: return names
        for (child in children) {
            if (!child.isDirectory) {
                continue
            }
            val name = child.name
            if (name.startsWith(".") || name.startsWith("plugin-clone-") ||
                name.startsWith("skill-clone-") || name.startsWith("slop-tmp-")
            ) {
                continue
            }
            if (requireNonEmptyOrSkillMd) {
                val skillMd = File(child, "SKILL.md")
                val inner = child.listFiles()
                if (!skillMd.isFile && (inner == null || inner.isEmpty())) {
                    continue
                }
            }
            names.add(name)
        }
        names.sort()
        return names
    }

    private fun toJsonArray(items: List<String>): JSONArray {
        val arr = JSONArray()
        for (item in items) {
            arr.put(item)
        }
        return arr
    }

    @JvmStatic
    fun sanitizeId(rawId: String?): String {
        if (rawId == null) {
            return ""
        }
        val trimmed = rawId.trim()
        if (trimmed.isEmpty() || trimmed.length > 128 ||
            trimmed[0] == '.' || trimmed.contains("..")
        ) {
            return ""
        }
        for (i in 0 until trimmed.length) {
            val c = trimmed[i]
            val ok = (c in 'a'..'z') ||
                (c in 'A'..'Z') ||
                (c in '0'..'9') ||
                c == '.' || c == '_' || c == '-'
            if (!ok) {
                return ""
            }
        }
        return trimmed
    }

    @JvmStatic
    internal fun buildJobLockKey(isPlugin: Boolean, safeId: String): String {
        return (if (isPlugin) "plugin:" else "skill:") + safeId
    }

    private fun safeLogWarn(message: String) {
        try {
            Log.w(TAG, message)
        } catch (_: Throwable) {
            // Pure-JVM unit tests use android.jar stubs
        }
    }

    @JvmStatic
    fun installAsync(context: Context?, itemJson: String?, emitter: EventEmitter?): String {
        val out = JSONObject()
        try {
            val req = JSONObject(requireNotNull(itemJson) { "Empty itemJson" })
            val kind = McpConfigManager.safeOptString(req, "kind", "").trim()
            if ("mcp".equals(kind, ignoreCase = true)) {
                return McpConfigManager.handleMcpRequest(context?.filesDir, req)
            }
            val safeId = sanitizeId(req.optString("id", ""))
            val name = req.optString("name", safeId)
            val description = req.optString("description", "")
            val isPlugin = req.optBoolean("isPlugin", false)
            val repoUrl = req.optString("repoUrl", "").trim()
            val subPath = req.optString("subPath", "").trim()

            if (safeId.isEmpty()) {
                out.put("ok", false)
                out.put("error", "Invalid item id")
                return out.toString()
            }

            val lockKey = buildJobLockKey(isPlugin, safeId)
            if (ACTIVE_JOBS.putIfAbsent(lockKey, true) != null) {
                out.put("ok", false)
                out.put("error", "Installation already in progress for $safeId")
                return out.toString()
            }

            var workerStarted = false
            try {
                val jobId = UUID.randomUUID().toString()
                val appCtx = context?.applicationContext
                if (appCtx == null) {
                    out.put("ok", false)
                    out.put("error", "App context unavailable")
                    return out.toString()
                }

                try {
                    installExecutor.execute {
                        try {
                            emitSafe(
                                emitter, jobId, safeId, isPlugin, "starting",
                                "Starting installation of $name...", false, true
                            )
                            if (isPlugin) {
                                installPlugin(appCtx, jobId, safeId, name, description, repoUrl, emitter)
                            } else {
                                installSkill(appCtx, jobId, safeId, name, description, repoUrl, subPath, emitter)
                            }
                            emitSafe(
                                emitter, jobId, safeId, isPlugin, "done",
                                (if (isPlugin) "Plugin " else "Skill ") + name + " installed and ready.",
                                true, true
                            )
                        } catch (t: Throwable) {
                            Log.e(TAG, "Install failed for $safeId: ${t.message}", t)
                            val err = t.message ?: t.javaClass.simpleName
                            emitSafe(emitter, jobId, safeId, isPlugin, "error", "Failed: $err", true, false)
                        } finally {
                            ACTIVE_JOBS.remove(lockKey)
                        }
                    }
                } catch (_: RejectedExecutionException) {
                    out.put("ok", false)
                    out.put("error", "Too many concurrent installations, please retry")
                    return out.toString()
                }
                workerStarted = true

                out.put("ok", true)
                out.put("jobId", jobId)
                out.put("id", safeId)
            } finally {
                if (!workerStarted) {
                    ACTIVE_JOBS.remove(lockKey)
                }
            }
        } catch (e: Exception) {
            try {
                out.put("ok", false)
                out.put("error", e.message)
            } catch (_: Exception) {
            }
        }
        return out.toString()
    }

    @JvmStatic
    fun uninstall(context: Context?, id: String?, isPlugin: Boolean): String {
        return uninstall(context?.filesDir, id, isPlugin)
    }

    @JvmStatic
    internal fun uninstall(filesDir: File?, id: String?, isPlugin: Boolean): String {
        val out = JSONObject()
        try {
            if (filesDir == null) {
                out.put("ok", false)
                out.put("error", "App files directory unavailable")
                return out.toString()
            }
            val safeId = sanitizeId(id)
            if (safeId.isEmpty()) {
                out.put("ok", false)
                out.put("error", "Invalid item id")
                return out.toString()
            }
            val lockKey = buildJobLockKey(isPlugin, safeId)
            if (ACTIVE_JOBS.putIfAbsent(lockKey, true) != null) {
                out.put("ok", false)
                out.put("error", "Operation already in progress for $safeId")
                return out.toString()
            }
            try {
                val parent = File(filesDir, if (isPlugin) ".gemini/config/plugins" else ".gemini/config/skills")
                val target = File(parent, safeId)
                if (!PathSafety.isInside(parent, target) || target == parent) {
                    out.put("ok", false)
                    out.put("error", "Invalid target path")
                    return out.toString()
                }
                deleteRecursive(target)
                out.put("ok", true)
                out.put("id", safeId)
            } finally {
                ACTIVE_JOBS.remove(lockKey)
            }
        } catch (e: Exception) {
            try {
                out.put("ok", false)
                out.put("error", e.message)
            } catch (_: Exception) {
            }
        }
        return out.toString()
    }

    private fun emitSafe(
        emitter: EventEmitter?,
        jobId: String?,
        id: String?,
        isPlugin: Boolean,
        status: String?,
        message: String?,
        done: Boolean,
        ok: Boolean
    ) {
        emitter?.emit(jobId, id, isPlugin, status, message, done, ok)
    }

    @Throws(IOException::class)
    private fun installPlugin(
        context: Context,
        jobId: String,
        safeId: String,
        name: String,
        description: String,
        repoUrl: String,
        emitter: EventEmitter?
    ) {
        val pluginsDir = getPluginsDir(context)
        if (!pluginsDir.isDirectory && !pluginsDir.mkdirs()) {
            throw IOException("Cannot create plugins directory")
        }
        val targetDir = File(pluginsDir, safeId)
        if (!PathSafety.isInside(pluginsDir, targetDir)) {
            throw IOException("Unsafe plugin target path")
        }

        if ("rtk".equals(safeId, ignoreCase = true)) {
            installRtkPlugin(context, jobId, safeId, name, description, targetDir, repoUrl, emitter)
            return
        }

        if (repoUrl.isEmpty()) {
            if (!targetDir.isDirectory && !targetDir.mkdirs()) {
                throw IOException("Cannot create plugin directory")
            }
            ensurePluginManifestAndRules(targetDir, safeId, name, description, null)
            return
        }

        val workDir = createTempWorkDir(context, "cat_plugin_")
        try {
            val zipFile = File(workDir, "repo.zip")
            val extractDir = File(workDir, "extracted")
            val archiveUrl = resolveGitHubArchiveUrl(repoUrl)
            emitSafe(
                emitter, jobId, safeId, true, "downloading",
                "Downloading $name archive...", false, true
            )
            downloadToFile(archiveUrl, zipFile)

            emitSafe(
                emitter, jobId, safeId, true, "extracting",
                "Unpacking plugin files & skills...", false, true
            )
            unzipSafely(zipFile, extractDir)
            val repoRoot = findSingleRootDir(extractDir)

            val stagingDir = createSiblingStagingDir(targetDir, ".stage_plugin_")
            try {
                copyDirectory(repoRoot, stagingDir)
                ensurePluginManifestAndRules(stagingDir, safeId, name, description, repoRoot)
                unpackContainerSkills(repoRoot, File(stagingDir, "skills"), false, null, false)
                makeScriptsExecutable(stagingDir)
                replaceDirectoryAtomically(stagingDir, targetDir)
            } finally {
                if (stagingDir.exists()) {
                    deleteRecursive(stagingDir)
                }
            }
        } finally {
            deleteRecursive(workDir)
        }
    }

    @Throws(IOException::class)
    private fun installRtkPlugin(
        context: Context,
        jobId: String,
        safeId: String,
        name: String,
        description: String,
        targetDir: File,
        repoUrl: String,
        emitter: EventEmitter?
    ) {
        val filesDir = context.filesDir
        val usrBin = File(filesDir, "usr/bin")
        val runtimeBin = File(filesDir, "runtime/bin")
        val usrRtk = File(usrBin, "rtk")
        val runtimeRtk = File(runtimeBin, "rtk")
        var activeRtk: File? = when {
            usrRtk.isFile -> usrRtk
            runtimeRtk.isFile -> runtimeRtk
            else -> null
        }

        if (activeRtk == null) {
            val workDir = createTempWorkDir(context, "cat_rtk_")
            try {
                val tarFile = File(workDir, "rtk.tar.gz")
                val extractDir = File(workDir, "extract")
                emitSafe(
                    emitter, jobId, safeId, true, "downloading",
                    "Downloading RTK $RTK_VERSION ARM64 binary...", false, true
                )
                downloadToFile(RTK_RELEASE_TAR_GZ, tarFile)
                verifyFileSha256(tarFile, RTK_RELEASE_SHA256, "RTK $RTK_VERSION")

                emitSafe(
                    emitter, jobId, safeId, true, "extracting",
                    "Extracting RTK runtime binary...", false, true
                )
                FileInputStream(tarFile).use { fis ->
                    TarExtractor.untarGz(fis, extractDir)
                }
                val foundBin = findFileNamed(extractDir, "rtk")
                if (foundBin == null || !foundBin.isFile) {
                    throw IOException("RTK binary not found inside release archive")
                }
                if (!usrBin.isDirectory && !usrBin.mkdirs()) {
                    throw IOException("Cannot create usr/bin directory")
                }
                val tmpRtk = File(usrBin, ".rtk.${UUID.randomUUID()}.tmp")
                try {
                    copyFile(foundBin, tmpRtk)
                    FileModeUtil.setExec(tmpRtk)
                    if (!tmpRtk.renameTo(usrRtk)) {
                        try {
                            Os.rename(tmpRtk.path, usrRtk.path)
                        } catch (_: Throwable) {
                            if (usrRtk.exists()) {
                                usrRtk.delete()
                            }
                            if (!tmpRtk.renameTo(usrRtk)) {
                                copyFile(tmpRtk, usrRtk)
                            }
                        }
                    }
                    FileModeUtil.setExec(usrRtk)
                } finally {
                    if (tmpRtk.exists()) {
                        tmpRtk.delete()
                    }
                }
                activeRtk = usrRtk
            } finally {
                deleteRecursive(workDir)
            }
        } else {
            FileModeUtil.setExec(activeRtk)
        }

        if (!targetDir.isDirectory && !targetDir.mkdirs()) {
            throw IOException("Cannot create RTK plugin directory")
        }
        val rulesDir = File(targetDir, "rules")
        if (!rulesDir.isDirectory) {
            rulesDir.mkdirs()
        }
        writePluginJson(
            targetDir,
            safeId,
            if (name.isEmpty()) "RTK" else name,
            if (description.isEmpty()) "Runtime Tool Kit" else description
        )
        AtomicFileWriter.writeText(File(rulesDir, "AGENTS.md"), RTK_RULES_AGENTS_MD)

        // Best-effort: fetch repo skills if present and run rtk init
        if (repoUrl.isNotEmpty()) {
            val repoWork = createTempWorkDir(context, "cat_rtk_repo_")
            try {
                val zipFile = File(repoWork, "repo.zip")
                val extractDir = File(repoWork, "extract")
                downloadToFile(resolveGitHubArchiveUrl(repoUrl), zipFile)
                unzipSafely(zipFile, extractDir)
                val repoRoot = findSingleRootDir(extractDir)
                unpackContainerSkills(repoRoot, File(targetDir, "skills"), false, null, false)
            } catch (e: Exception) {
                Log.w(TAG, "Optional RTK skills archive fetch skipped: ${e.message}")
            } finally {
                deleteRecursive(repoWork)
            }
        }

        runRtkInitBestEffort(filesDir, activeRtk)
    }

    private fun runRtkInitBestEffort(filesDir: File, rtkBin: File?) {
        if (rtkBin == null || !rtkBin.canExecute()) {
            return
        }
        try {
            // External rtk v1.3.0 CLI --agent enum value targeting ~/.gemini/AGENTS.md:
            val pb = ProcessBuilder(
                rtkBin.absolutePath, "init", "--agent", "antigravity", "--global", "--auto-patch"
            )
            pb.directory(filesDir)
            pb.environment()["HOME"] = filesDir.absolutePath
            pb.environment()["PATH"] =
                "${filesDir.absolutePath}/usr/bin:${filesDir.absolutePath}/runtime/bin:/system/bin"
            runBoundedWithDrain(pb, 10_000L, "RtkInitDrain")
        } catch (t: Throwable) {
            Log.w(TAG, "rtk init skipped: ${t.message}")
        }
    }

    /**
     * Runs a child process with merged stderr->stdout drained on a daemon thread so a
     * child writing > 64 KiB can never deadlock on a full pipe buffer (API 24+ safe).
     *
     * @return `true` if the process exited before [timeoutMs], `false` if killed.
     */
    @JvmStatic
    @Throws(IOException::class, InterruptedException::class)
    internal fun runBoundedWithDrain(
        pb: ProcessBuilder,
        timeoutMs: Long,
        drainThreadName: String?
    ): Boolean {
        pb.redirectErrorStream(true)
        val p = pb.start()
        try {
            p.outputStream.close()
        } catch (_: IOException) {
        }
        val drainer = Thread({
            try {
                p.inputStream.use { input ->
                    StreamDrain.drain(input)
                }
            } catch (_: IOException) {
            }
        }, drainThreadName ?: "ProcessDrain")
        drainer.isDaemon = true
        drainer.start()

        val exited = java.util.concurrent.CountDownLatch(1)
        val waiter = Thread({
            try {
                p.waitFor()
            } catch (_: InterruptedException) {
            } finally {
                exited.countDown()
            }
        }, "${drainThreadName ?: "ProcessDrain"}-Waiter")
        waiter.isDaemon = true
        waiter.start()

        val finished = exited.await(maxOf(0L, timeoutMs), TimeUnit.MILLISECONDS)
        if (!finished) {
            destroyProcessCompat(p)
            waiter.interrupt()
        }
        try {
            drainer.join(1000L)
        } catch (_: InterruptedException) {
            Thread.currentThread().interrupt()
        }
        return finished
    }

    private fun destroyProcessCompat(p: Process) {
        if (android.os.Build.VERSION.SDK_INT >= android.os.Build.VERSION_CODES.O) {
            try {
                p.destroyForcibly()
                return
            } catch (_: Throwable) {
            }
        }
        try {
            p.destroy()
        } catch (_: Throwable) {
        }
    }

    @Throws(IOException::class)
    private fun createSiblingStagingDir(targetDir: File, prefix: String): File {
        val parent = targetDir.parentFile ?: throw IOException("Target has no parent directory")
        if (!parent.isDirectory && !parent.mkdirs()) {
            throw IOException("Cannot create parent directory: ${parent.absolutePath}")
        }
        val staging = File(parent, "$prefix${UUID.randomUUID()}")
        if (!staging.mkdirs()) {
            throw IOException("Cannot create staging directory: ${staging.absolutePath}")
        }
        return staging
    }

    @Throws(IOException::class)
    private fun replaceDirectoryAtomically(stagingDir: File, targetDir: File) {
        val parent = targetDir.parentFile ?: throw IOException("Target has no parent directory")
        val backupDir = File(parent, ".bak_${targetDir.name}_${UUID.randomUUID()}")
        var movedOldToBackup = false
        try {
            if (targetDir.exists() || isSymbolicLink(targetDir)) {
                if (targetDir.renameTo(backupDir)) {
                    movedOldToBackup = true
                } else {
                    deleteRecursive(targetDir)
                }
            }
            if (!stagingDir.renameTo(targetDir)) {
                copyDirectory(stagingDir, targetDir)
                deleteRecursive(stagingDir)
            }
            if (movedOldToBackup) {
                deleteRecursive(backupDir)
            }
        } catch (t: Throwable) {
            if (movedOldToBackup && !targetDir.exists() && backupDir.exists()) {
                backupDir.renameTo(targetDir)
            }
            if (t is IOException) throw t
            throw IOException("Failed to swap installed directory: ${t.message}", t)
        }
    }

    @Throws(IOException::class)
    private fun installSkill(
        context: Context,
        jobId: String,
        safeId: String,
        name: String,
        description: String,
        repoUrl: String,
        subPath: String,
        emitter: EventEmitter?
    ) {
        val skillsDir = getSkillsDir(context)
        if (!skillsDir.isDirectory && !skillsDir.mkdirs()) {
            throw IOException("Cannot create skills directory")
        }
        val targetDir = File(skillsDir, safeId)
        if (!PathSafety.isInside(skillsDir, targetDir)) {
            throw IOException("Unsafe skill target path")
        }

        if (repoUrl.isEmpty()) {
            emitSafe(
                emitter, jobId, safeId, false, "extracting",
                "Deploying built-in skill assets...", false, true
            )
            val builtinSrc = findBuiltinSkillDir(context, safeId)
            deleteRecursive(targetDir)
            if (builtinSrc != null && builtinSrc.isDirectory) {
                copyDirectory(builtinSrc, targetDir)
            } else {
                targetDir.mkdirs()
            }
            ensureSkillMd(targetDir, safeId, name, description)
            makeScriptsExecutable(targetDir)
            return
        }

        val workDir = createTempWorkDir(context, "cat_skill_")
        try {
            val zipFile = File(workDir, "repo.zip")
            val extractDir = File(workDir, "extracted")
            val archiveUrl = resolveGitHubArchiveUrl(repoUrl)
            emitSafe(
                emitter, jobId, safeId, false, "downloading",
                "Downloading $name from GitHub...", false, true
            )
            downloadToFile(archiveUrl, zipFile)

            emitSafe(
                emitter, jobId, safeId, false, "extracting",
                "Extracting skill files...", false, true
            )
            unzipSafely(zipFile, extractDir)
            val repoRoot = findSingleRootDir(extractDir)

            val sourceDir: File
            val shouldUnpackContainerSkills: Boolean
            if (subPath.isNotEmpty()) {
                val cleanSub = EDGE_SLASH_PATTERN.matcher(subPath.replace('\\', '/')).replaceAll("")
                if (cleanSub.contains("..") || cleanSub.indexOf('\u0000') >= 0) {
                    throw IOException("Unsafe subPath: $subPath")
                }
                val subDir = File(repoRoot, cleanSub)
                if (!PathSafety.isInside(repoRoot, subDir) || !subDir.isDirectory) {
                    throw IOException("Skill subPath not found in repository: $cleanSub")
                }
                sourceDir = subDir
                shouldUnpackContainerSkills = false
            } else {
                sourceDir = repoRoot
                shouldUnpackContainerSkills = true
            }

            val stagingDir = createSiblingStagingDir(targetDir, ".stage_skill_")
            try {
                copyDirectory(sourceDir, stagingDir)
                ensureSkillMd(stagingDir, safeId, name, description)
                makeScriptsExecutable(stagingDir)
                replaceDirectoryAtomically(stagingDir, targetDir)
            } finally {
                if (stagingDir.exists()) {
                    deleteRecursive(stagingDir)
                }
            }
            if (shouldUnpackContainerSkills) {
                // Also unpack individual child skills in vault repos so language_server discovers them directly
                unpackContainerSkills(repoRoot, skillsDir, true, safeId, true)
            }
        } finally {
            deleteRecursive(workDir)
        }
    }

    private fun findBuiltinSkillDir(context: Context, safeId: String): File? {
        val builtinRoot = getBuiltinSkillsDir(context)
        if (!builtinRoot.isDirectory) {
            return null
        }
        val candidates = arrayOf(
            safeId,
            safeId.replace('-', '_'),
            safeId.replace('_', '-')
        )
        for (cand in candidates) {
            val f = File(builtinRoot, cand)
            if (f.isDirectory) {
                return f
            }
        }
        return null
    }

    private fun ensureSkillMd(skillDir: File, safeId: String, name: String?, description: String?) {
        if (!skillDir.isDirectory) {
            skillDir.mkdirs()
        }
        val skillMd = File(skillDir, "SKILL.md")
        if (skillMd.isFile) {
            return
        }
        val cleanDesc = (description ?: safeId).replace('\n', ' ').trim()
        val title = if (!name.isNullOrEmpty()) name else safeId
        val content = "---\nname: $safeId\ndescription: $cleanDesc\n---\n\n# $title\n\n$cleanDesc\n"
        AtomicFileWriter.writeText(skillMd, content)
    }

    @Throws(IOException::class)
    private fun ensurePluginManifestAndRules(
        targetDir: File,
        safeId: String,
        name: String?,
        description: String?,
        repoRoot: File?
    ) {
        val rootManifest = File(targetDir, "plugin.json")
        if (!rootManifest.isFile) {
            val altPg = File(targetDir, ".paragrav-plugin/plugin.json")
            val altAg = File(targetDir, ".antigravity-plugin/plugin.json")
            val altClaude = File(targetDir, ".claude-plugin/plugin.json")
            if (altPg.isFile) {
                copyFile(altPg, rootManifest)
            } else if (altAg.isFile) {
                copyFile(altAg, rootManifest)
            } else if (altClaude.isFile) {
                copyFile(altClaude, rootManifest)
            } else {
                writePluginJson(targetDir, safeId, name, description)
            }
        }

        val rulesDir = File(targetDir, "rules")
        if (!rulesDir.isDirectory) {
            rulesDir.mkdirs()
        }
        val agentsMd = File(rulesDir, "AGENTS.md")
        if (!agentsMd.isFile) {
            var srcRule: File? = null
            val antislopMd = File(rulesDir, "antislop.md")
            if (antislopMd.isFile) {
                srcRule = antislopMd
            }
            if (srcRule == null) {
                val ruleFiles = rulesDir.listFiles()
                if (ruleFiles != null) {
                    Arrays.sort(ruleFiles)
                    for (rf in ruleFiles) {
                        if (rf.isFile && rf.name.lowercase(Locale.US).endsWith(".md")) {
                            srcRule = rf
                            break
                        }
                    }
                }
            }
            if (srcRule == null) {
                val searchBase = repoRoot ?: targetDir
                for (cand in arrayOf("AGENTS.md", "GEMINI.md", "CLAUDE.md", "README.md")) {
                    val f = File(searchBase, cand)
                    if (f.isFile) {
                        srcRule = f
                        break
                    }
                }
            }
            if (srcRule != null) {
                copyFile(srcRule, agentsMd)
            } else {
                val title = if (!name.isNullOrEmpty()) name else safeId
                val desc = if (!description.isNullOrEmpty()) description else title
                AtomicFileWriter.writeText(agentsMd, "# $title\n\n$desc\n")
            }
        }
    }

    private fun writePluginJson(pluginDir: File, safeId: String, name: String?, description: String?) {
        try {
            val meta = JSONObject()
            meta.put("uid", safeId)
            meta.put("name", safeId)
            meta.put("displayName", if (!name.isNullOrEmpty()) name else safeId)
            meta.put("version", "1.0.0")
            meta.put("description", description ?: "")
            AtomicFileWriter.writeText(File(pluginDir, "plugin.json"), meta.toString(2) + "\n")
        } catch (e: Exception) {
            Log.w(TAG, "writePluginJson fallback error: ${e.message}")
        }
    }

    @JvmStatic
    @Throws(IOException::class)
    internal fun unpackContainerSkills(
        repoRoot: File?,
        destSkillsDir: File,
        requireSkillMd: Boolean,
        ownerSkillId: String?,
        sharedSkillsDir: Boolean
    ) {
        if (repoRoot == null || !repoRoot.isDirectory) {
            return
        }
        val copyBuf = ByteArray(32768)
        for (rel in SKILL_CONTAINERS) {
            val sdir = File(repoRoot, rel)
            if (!sdir.isDirectory) {
                continue
            }
            val children = sdir.listFiles() ?: continue
            for (child in children) {
                if (!child.isDirectory) {
                    continue
                }
                val cname = sanitizeId(child.name)
                if (cname.isEmpty()) {
                    continue
                }
                if (requireSkillMd && !File(child, "SKILL.md").isFile) {
                    continue
                }
                if (sharedSkillsDir && cname == ownerSkillId) {
                    continue
                }
                val childLockKey = buildJobLockKey(false, cname)
                var acquiredLock = false
                if (sharedSkillsDir) {
                    if (ACTIVE_JOBS.putIfAbsent(childLockKey, true) != null) {
                        safeLogWarn("Skipping unpack of busy skill target: $cname")
                        continue
                    }
                    acquiredLock = true
                }
                try {
                    if (!destSkillsDir.isDirectory) {
                        destSkillsDir.mkdirs()
                    }
                    val outChild = File(destSkillsDir, cname)
                    if (!PathSafety.isInside(destSkillsDir, outChild)) {
                        continue
                    }
                    if (sharedSkillsDir && !canOverwriteSharedSkill(outChild, ownerSkillId)) {
                        safeLogWarn("Refusing to overwrite unrelated installed skill: $cname")
                        continue
                    }
                    if (outChild.canonicalPath != child.canonicalPath) {
                        deleteRecursive(outChild)
                        copyDirectory(child, outChild, copyBuf)
                        if (sharedSkillsDir && !ownerSkillId.isNullOrEmpty()) {
                            AtomicFileWriter.writeText(
                                File(outChild, VAULT_OWNER_MARKER),
                                "$ownerSkillId\n"
                            )
                        }
                        makeScriptsExecutable(outChild)
                    }
                } finally {
                    if (acquiredLock) {
                        ACTIVE_JOBS.remove(childLockKey)
                    }
                }
            }
        }
    }

    private fun canOverwriteSharedSkill(outChild: File, ownerSkillId: String?): Boolean {
        if (!outChild.exists()) {
            return true
        }
        if (ownerSkillId.isNullOrEmpty()) {
            return false
        }
        val marker = File(outChild, VAULT_OWNER_MARKER)
        if (!marker.isFile) {
            return false
        }
        val recorded = readBoundedUtf8(marker, 256).trim()
        return ownerSkillId == recorded
    }

    private fun makeScriptsExecutable(root: File) {
        val scripts = File(root, "scripts")
        if (scripts.isDirectory) {
            FileModeUtil.recursiveSetExec(scripts)
        }
    }

    @JvmStatic
    @Throws(IOException::class)
    internal fun verifyFileSha256(file: File?, expectedSha256: String?, label: String) {
        if (file == null || !file.isFile) {
            throw IOException("$label archive missing for SHA-256 verification")
        }
        if (expectedSha256 == null || !SHA256_HEX_PATTERN.matcher(expectedSha256).matches()) {
            throw IOException("$label expected SHA-256 checksum is invalid")
        }
        val actual: String? = try {
            Sha256.of(file)
        } catch (e: Exception) {
            throw IOException("$label SHA-256 calculation failed: ${e.message}", e)
        }
        if (actual == null || actual.length != 64) {
            file.delete()
            throw IOException("$label SHA-256 calculation returned invalid digest")
        }
        val expLower = expectedSha256.lowercase(Locale.US)
        val actLower = actual.lowercase(Locale.US)
        val expBytes = expLower.toByteArray(StandardCharsets.UTF_8)
        val actBytes = actLower.toByteArray(StandardCharsets.UTF_8)
        if (!MessageDigest.isEqual(expBytes, actBytes)) {
            file.delete()
            throw IOException("$label SHA-256 mismatch: expected $expLower, got $actLower")
        }
    }

    @JvmStatic
    @Throws(IOException::class)
    internal fun validateDownloadUrl(urlStr: String?) {
        if (urlStr == null) {
            throw IOException("Empty download URL")
        }
        val u = urlStr.trim()
        if (u.isEmpty()) {
            throw IOException("Empty download URL")
        }
        for (i in 0 until u.length) {
            val c = u[i].code
            if (c <= 0x20 || c == 0x7f) {
                throw IOException("Unsafe characters in download URL")
            }
        }
        val uri = try {
            // Parse URI FIRST before URL so Android ART (libcore) cannot silently
            // normalize away ".." path-traversal segments during new URL(u).
            URI(u)
        } catch (e: Exception) {
            throw IOException("Invalid download URL: $urlStr", e)
        }
        val scheme = uri.scheme
        if (!"https".equals(scheme, ignoreCase = true)) {
            throw IOException("Only HTTPS catalogue download URLs are allowed: $urlStr")
        }
        if (uri.rawUserInfo != null) {
            throw IOException("Credentials in download URL are not allowed")
        }
        val uriPort = uri.port
        if (uriPort != -1 && uriPort != 443) {
            throw IOException("Non-standard HTTPS port is not allowed in download URL")
        }
        val uriHost = uri.host
        if (uriHost == null || !TRUSTED_DOWNLOAD_HOSTS.contains(uriHost.lowercase(Locale.US))) {
            throw IOException("Untrusted catalogue download host: $uriHost")
        }
        val rawPath = uri.rawPath
        if (rawPath.isNullOrEmpty()) {
            throw IOException("Unsafe path in download URL")
        }
        val lowerPath = rawPath.lowercase(Locale.US)
        if (lowerPath.contains("\\") ||
            lowerPath.contains("%5c") ||
            lowerPath.contains("%2e%2e") ||
            lowerPath.contains(".%2e") ||
            lowerPath.contains("%2e.")
        ) {
            throw IOException("Unsafe path in download URL")
        }
        val segments = rawPath.split('/')
        for (seg in segments) {
            if (".." == seg) {
                throw IOException("Path traversal in download URL")
            }
        }
        val url = try {
            uri.toURL()
        } catch (e: Exception) {
            throw IOException("Invalid download URL: $urlStr", e)
        }
        if (!"https".equals(url.protocol, ignoreCase = true)) {
            throw IOException("Only HTTPS catalogue download URLs are allowed: $urlStr")
        }
        if (url.userInfo != null) {
            throw IOException("Credentials in download URL are not allowed")
        }
        val port = url.port
        if (port != -1 && port != 443) {
            throw IOException("Non-standard HTTPS port is not allowed in download URL")
        }
        val host = url.host
        if (host == null || !TRUSTED_DOWNLOAD_HOSTS.contains(host.lowercase(Locale.US))) {
            throw IOException("Untrusted catalogue download host: $host")
        }
    }

    private fun isValidGitHubSegment(segment: String?): Boolean {
        if (segment.isNullOrEmpty() || segment.length > 100) {
            return false
        }
        if ("." == segment || ".." == segment || segment.contains("..")) {
            return false
        }
        for (i in 0 until segment.length) {
            val c = segment[i]
            val ok = (c in 'a'..'z') ||
                (c in 'A'..'Z') ||
                (c in '0'..'9') ||
                c == '.' || c == '_' || c == '-'
            if (!ok) {
                return false
            }
        }
        return true
    }

    @JvmStatic
    @Throws(IOException::class)
    fun resolveGitHubArchiveUrl(repoUrl: String?): String {
        if (repoUrl == null || repoUrl.trim().isEmpty()) {
            throw IOException("Empty repository URL")
        }
        var u = repoUrl.trim()
        if (u.lowercase(Locale.US).endsWith(".zip")) {
            validateDownloadUrl(u)
            return u
        }
        if (u.startsWith("git@github.com:")) {
            u = "https://github.com/" + u.substring("git@github.com:".length)
        } else if (u.startsWith("http://github.com/")) {
            u = "https://github.com/" + u.substring("http://github.com/".length)
        }
        if (u.endsWith(".git")) {
            u = u.substring(0, u.length - 4)
        }
        while (u.endsWith("/")) {
            u = u.substring(0, u.length - 1)
        }
        if (!u.startsWith("https://github.com/")) {
            throw IOException("Unsupported repository URL (expected GitHub HTTPS URL): $repoUrl")
        }
        val path = u.substring("https://github.com/".length)
        val parts = path.split('/')
        if (parts.size < 2 || !isValidGitHubSegment(parts[0]) || !isValidGitHubSegment(parts[1])) {
            throw IOException("Invalid GitHub repository path: $repoUrl")
        }
        val archiveUrl = "https://github.com/${parts[0]}/${parts[1]}/archive/HEAD.zip"
        validateDownloadUrl(archiveUrl)
        return archiveUrl
    }

    @Throws(IOException::class)
    private fun downloadToFile(urlStr: String, destFile: File) {
        var currentUrl = urlStr
        for (redirect in 0 until 6) {
            validateDownloadUrl(currentUrl)
            val conn = URL(currentUrl).openConnection() as HttpURLConnection
            try {
                conn.instanceFollowRedirects = false
                conn.connectTimeout = 30000
                conn.readTimeout = 60000
                conn.requestMethod = "GET"
                conn.setRequestProperty("User-Agent", "Paragrav-Android")
                val code = conn.responseCode
                if (code == HttpURLConnection.HTTP_MOVED_PERM ||
                    code == HttpURLConnection.HTTP_MOVED_TEMP ||
                    code == 307 || code == 308
                ) {
                    val loc = conn.getHeaderField("Location")
                    if (loc == null || loc.trim().isEmpty()) {
                        throw IOException("Redirect without Location header from $currentUrl")
                    }
                    val trimmedLoc = loc.trim()
                    val lowerLoc = trimmedLoc.lowercase(Locale.US)
                    if (lowerLoc.contains("..") || lowerLoc.contains("\\") ||
                        lowerLoc.contains("%5c") ||
                        lowerLoc.contains("%2e%2e") ||
                        lowerLoc.contains(".%2e") ||
                        lowerLoc.contains("%2e.")
                    ) {
                        throw IOException("Unsafe redirect Location path: $trimmedLoc")
                    }
                    currentUrl = if (lowerLoc.startsWith("https://") || lowerLoc.startsWith("http://")) {
                        trimmedLoc
                    } else {
                        URL(URL(currentUrl), trimmedLoc).toString()
                    }
                    validateDownloadUrl(currentUrl)
                    continue
                }
                if (code < 200 || code >= 300) {
                    throw IOException("HTTP $code downloading $currentUrl")
                }
                val contentLength = conn.contentLengthLong
                if (contentLength > MAX_DOWNLOAD_BYTES) {
                    throw IOException("Download exceeds maximum allowed size ($MAX_DOWNLOAD_BYTES bytes)")
                }
                var totalRead = 0L
                try {
                    BufferedInputStream(conn.inputStream, 65536).use { input ->
                        BufferedOutputStream(FileOutputStream(destFile), 65536).use { out ->
                            val buf = ByteArray(32768)
                            var n: Int
                            while (input.read(buf).also { n = it } != -1) {
                                totalRead += n
                                if (totalRead > MAX_DOWNLOAD_BYTES) {
                                    throw IOException("Download exceeds maximum allowed size ($MAX_DOWNLOAD_BYTES bytes)")
                                }
                                out.write(buf, 0, n)
                            }
                        }
                    }
                } catch (e: IOException) {
                    destFile.delete()
                    throw e
                }
                return
            } finally {
                conn.disconnect()
            }
        }
        throw IOException("Too many HTTP redirects downloading $urlStr")
    }

    @JvmStatic
    @Throws(IOException::class)
    internal fun unzipSafely(zipFile: File, destDir: File) {
        unzipSafely(zipFile, destDir, MAX_ZIP_UNCOMPRESSED_BYTES, MAX_ZIP_ENTRIES)
    }

    @JvmStatic
    @Throws(IOException::class)
    internal fun unzipSafely(zipFile: File, destDir: File, maxTotalBytes: Long, maxEntries: Int) {
        if (!destDir.isDirectory && !destDir.mkdirs()) {
            throw IOException("Cannot create extract directory: $destDir")
        }
        val canonDest = destDir.canonicalFile
        val buf = ByteArray(32768)
        var entryCount = 0
        var totalBytes = 0L
        ZipInputStream(BufferedInputStream(FileInputStream(zipFile), 65536)).use { zis ->
            var entry: ZipEntry?
            while (zis.nextEntry.also { entry = it } != null) {
                val currentEntry = entry!!
                val rawName = currentEntry.name
                if (rawName.isNullOrEmpty()) {
                    zis.closeEntry()
                    continue
                }
                entryCount++
                if (entryCount > maxEntries) {
                    throw IOException("ZIP archive exceeds maximum entry count ($maxEntries)")
                }
                val normalized = validateZipEntryName(rawName)
                val declaredSize = currentEntry.size
                if (declaredSize > maxTotalBytes) {
                    throw IOException("ZIP entry exceeds maximum uncompressed size ($maxTotalBytes bytes): $rawName")
                }
                val out = File(canonDest, normalized)
                if (!PathSafety.isInside(canonDest, out)) {
                    throw IOException("Blocked unsafe zip entry: $rawName")
                }
                ensureNoSymlinkBetween(canonDest, out)
                if (currentEntry.isDirectory) {
                    if (isSymbolicLink(out)) {
                        throw IOException("Blocked symlink zip directory: $rawName")
                    }
                    if (!out.isDirectory && !out.mkdirs()) {
                        throw IOException("Cannot create directory: $out")
                    }
                } else {
                    if (out.canonicalFile == canonDest) {
                        throw IOException("Blocked zip entry targeting extract root: $rawName")
                    }
                    val parent = out.parentFile
                    if (parent != null) {
                        if (!PathSafety.isInside(canonDest, parent)) {
                            throw IOException("Blocked unsafe zip parent: $rawName")
                        }
                        if (!parent.isDirectory && !parent.mkdirs()) {
                            throw IOException("Cannot create parent directory: $parent")
                        }
                        ensureNoSymlinkBetween(canonDest, parent)
                    }
                    if (isSymbolicLink(out)) {
                        throw IOException("Blocked symlink zip target: $rawName")
                    }
                    BufferedOutputStream(FileOutputStream(out), 32768).use { os ->
                        var n: Int
                        while (zis.read(buf).also { n = it } != -1) {
                            totalBytes += n
                            if (totalBytes > maxTotalBytes) {
                                throw IOException("ZIP archive exceeds maximum uncompressed size ($maxTotalBytes bytes)")
                            }
                            os.write(buf, 0, n)
                        }
                    }
                }
                zis.closeEntry()
            }
        }
    }

    @Throws(IOException::class)
    private fun validateZipEntryName(rawName: String): String {
        if (rawName.indexOf('\u0000') >= 0) {
            throw IOException("Blocked zip entry with NUL byte")
        }
        val norm = rawName.replace('\\', '/')
        if (norm.startsWith("/")) {
            throw IOException("Blocked absolute zip entry: $rawName")
        }
        val parts = norm.split('/')
        for (part in parts) {
            if (".." == part) {
                throw IOException("Blocked zip path traversal entry: $rawName")
            }
        }
        return norm
    }

    @Throws(IOException::class)
    private fun ensureNoSymlinkBetween(rootCanon: File, target: File) {
        var cur: File? = target
        while (cur != null && cur != rootCanon) {
            if (isSymbolicLink(cur)) {
                throw IOException("Blocked symlink in extraction path: $cur")
            }
            cur = cur.parentFile
        }
    }

    internal fun findSingleRootDir(extractDir: File): File {
        val children = extractDir.listFiles()
        if (children != null) {
            val dirs = ArrayList<File>()
            var significantChildren = 0
            for (c in children) {
                val n = c.name
                if (n == "__MACOSX" || n.startsWith("__MACOSX") || n == ".DS_Store") {
                    continue
                }
                significantChildren++
                if (c.isDirectory) {
                    dirs.add(c)
                }
            }
            if (dirs.size == 1 && significantChildren == 1) {
                return dirs[0]
            }
        }
        return extractDir
    }

    private fun findFileNamed(dir: File, targetName: String): File? {
        val children = dir.listFiles() ?: return null
        for (c in children) {
            if (isSymbolicLink(c)) {
                continue
            }
            if (c.isFile && targetName == c.name) {
                return c
            }
            if (c.isDirectory) {
                val found = findFileNamed(c, targetName)
                if (found != null) {
                    return found
                }
            }
        }
        return null
    }

    @Throws(IOException::class)
    private fun createTempWorkDir(context: Context, prefix: String): File {
        val base = File(context.cacheDir, "catalogue_tmp")
        if (!base.isDirectory && !base.mkdirs()) {
            throw IOException("Cannot create cache work directory")
        }
        val dir = File(base, prefix + UUID.randomUUID().toString())
        if (!dir.mkdirs()) {
            throw IOException("Cannot create temp dir: $dir")
        }
        return dir
    }

    @Throws(IOException::class)
    private fun copyDirectory(src: File, dst: File) {
        copyDirectory(src, dst, ByteArray(32768))
    }

    @Throws(IOException::class)
    private fun copyDirectory(src: File, dst: File, buf: ByteArray) {
        if (!src.isDirectory) {
            return
        }
        if (!dst.isDirectory && !dst.mkdirs()) {
            throw IOException("Cannot create directory: $dst")
        }
        val children = src.listFiles() ?: return
        for (c in children) {
            if (isSymbolicLink(c)) {
                continue
            }
            val name = c.name
            if (".git" == name) {
                continue
            }
            val destChild = File(dst, name)
            if (c.isDirectory) {
                copyDirectory(c, destChild, buf)
            } else if (c.isFile) {
                copyFile(c, destChild, buf)
            }
        }
    }

    @Throws(IOException::class)
    private fun copyFile(src: File, dst: File, buf: ByteArray = ByteArray(32768)) {
        val parent = dst.parentFile
        if (parent != null && !parent.isDirectory && !parent.mkdirs()) {
            throw IOException("Cannot create parent dir for $dst")
        }
        FileInputStream(src).use { input ->
            FileOutputStream(dst).use { out ->
                var n: Int
                while (input.read(buf).also { n = it } != -1) {
                    out.write(buf, 0, n)
                }
            }
        }
    }

    @JvmStatic
    internal fun isSymbolicLink(f: File?): Boolean {
        if (f == null) {
            return false
        }
        // 1. Android API 21+ (including API 24-25 where java.nio.file is absent): native lstat(2)
        try {
            val st = Os.lstat(f.path)
            if (st != null) {
                return OsConstants.S_ISLNK(st.st_mode)
            }
        } catch (_: ErrnoException) {
            return false
        } catch (_: Throwable) {
            // Pure-JVM unit tests using tools/android.jar stubs throw RuntimeException("Stub!")
        }
        // 2. Pure JVM / Android API 26+: java.nio.file.Files.isSymbolicLink (cached reflection keeps API 24-25 safe)
        val handles = nioSymlinkHandles
        if (handles != null) {
            try {
                val path = handles.toPathMethod.invoke(f)
                val res = handles.isSymbolicLinkMethod.invoke(null, path)
                if (res is Boolean) {
                    return res
                }
            } catch (_: Throwable) {
            }
        }
        // 3. Conservative canonical-parent fallback
        return try {
            val parent = f.parentFile
            val fileInCanonDir = if (parent != null) {
                File(parent.canonicalFile, f.name)
            } else {
                f.absoluteFile
            }
            fileInCanonDir.canonicalFile != fileInCanonDir.absoluteFile
        } catch (_: IOException) {
            true
        }
    }

    @JvmStatic
    internal fun deleteRecursive(f: File?) {
        if (f == null) {
            return
        }
        if (isSymbolicLink(f)) {
            // Unlink the symlink itself without recursing into its target directory.
            f.delete()
            return
        }
        if (!f.exists()) {
            return
        }
        if (f.isDirectory) {
            val children = f.listFiles()
            if (children != null) {
                for (c in children) {
                    deleteRecursive(c)
                }
            }
        }
        f.delete()
    }
}

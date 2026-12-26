package com.paragrav.engine.opencode

import android.content.Context
import android.util.Log
import com.paragrav.runtime.RuntimeManager
import com.paragrav.util.MimeTypes
import org.json.JSONArray
import org.json.JSONObject
import java.io.BufferedInputStream
import java.io.BufferedOutputStream
import java.io.ByteArrayOutputStream
import java.io.File
import java.io.FileInputStream
import java.io.IOException
import java.io.InputStream
import java.net.InetAddress
import java.net.ServerSocket
import java.net.Socket
import java.net.URLEncoder
import java.security.MessageDigest
import java.security.SecureRandom
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale
import java.util.TimeZone
import java.util.concurrent.Executors
import java.util.concurrent.atomic.AtomicBoolean

/**
 * Same-origin loopback reverse proxy for OpenCode's official built-in v2 web SPA
 * (`opencode serve --hostname 127.0.0.1 --port <port>`).
 *
 * - Serves `assets/web/opencode/__oc_android_boot.js` at `/__oc_android_boot.js`.
 * - Intercepts token-gated `/__paragrav_engine/...` actions (switch back to
 *   Antigravity, sync BYOK/MCP, workspace, theme sync, splash dismiss).
 * - Forwards HTML navigations, static SPA assets, `/api/...` REST/SSE, legacy
 *   `/__oc_api/...`, and WebSocket upgrades (`/api/pty`, etc.) to `opencode serve`
 *   while injecting `Authorization: Basic` server-side so
 *   `OPENCODE_SERVER_PASSWORD` never reaches JS.
 * - Injects `window.__PARAGRAV_OC_BOOT__` + `<script src="/__oc_android_boot.js"></script>`
 *   into HTML responses and sets an `HttpOnly; SameSite=Strict` session cookie.
 */
class OpenCodeEngineProxy(
    context: Context,
    private val runtime: RuntimeManager
) {
    private val appContext: Context = context.applicationContext
    private val running = AtomicBoolean(false)
    private val sessionToken: String = randomHex(32)
    private var serverSocket: ServerSocket? = null
    private val pool = Executors.newCachedThreadPool()

    @Volatile private var upstreamPort: Int = 0
    @Volatile private var upstreamAuth: String = ""
    @Volatile private var boundPort: Int = 0

    fun getPort(): Int = boundPort

    fun getSessionToken(): String = sessionToken

    fun startUrl(csrfToken: String? = null): String {
        val port = if (boundPort > 0) boundPort else 0
        val base = "http://127.0.0.1:$port/"
        return if (csrfToken == null) base else "$base?csrf_token=$csrfToken"
    }

    fun updateUpstream(port: Int, authHeader: String) {
        upstreamPort = port
        upstreamAuth = authHeader
    }

    fun start(): Boolean {
        if (!running.compareAndSet(false, true)) return boundPort > 0
        return try {
            val ss = ServerSocket(0, 32, InetAddress.getByName("127.0.0.1"))
            serverSocket = ss
            boundPort = ss.localPort
            pool.execute { acceptLoop(ss) }
            true
        } catch (t: Throwable) {
            running.set(false)
            Log.w(TAG, "Failed to bind OpenCodeEngineProxy", t)
            false
        }
    }

    fun stop() {
        running.set(false)
        try { serverSocket?.close() } catch (_: Throwable) {}
        serverSocket = null
        boundPort = 0
        try { pool.shutdownNow() } catch (_: Throwable) {}
    }

    private fun acceptLoop(ss: ServerSocket) {
        while (running.get() && !ss.isClosed) {
            try {
                val client = ss.accept()
                pool.execute { handleClient(client) }
            } catch (_: Throwable) {
                if (!running.get()) break
            }
        }
    }

    private fun handleClient(client: Socket) {
        try {
            client.soTimeout = 30000
            val ins = BufferedInputStream(client.getInputStream())
            val outs = BufferedOutputStream(client.getOutputStream())
            val reqLine = readLineCrLf(ins) ?: return
            val parts = reqLine.split(" ")
            if (parts.size < 2) return
            val method = parts[0].uppercase(Locale.US)
            val rawTarget = parts[1]
            val target = if (rawTarget.startsWith("http://") || rawTarget.startsWith("https://")) {
                try { java.net.URI(rawTarget).rawPath + (java.net.URI(rawTarget).rawQuery?.let { "?$it" } ?: "") } catch (_: Exception) { "/" }
            } else rawTarget

            val headers = LinkedHashMap<String, String>()
            while (true) {
                val line = readLineCrLf(ins) ?: break
                if (line.isEmpty()) break
                val idx = line.indexOf(':')
                if (idx > 0) {
                    headers[line.substring(0, idx).trim().lowercase(Locale.US)] = line.substring(idx + 1).trim()
                }
            }

            val pathOnly = target.substringBefore('?')
            val querySuffix = if (target.contains('?')) target.substringAfter(pathOnly) else ""

            // Serve Paragrav's OpenCode Android boot script directly from assets.
            if (pathOnly == "/__oc_android_boot.js" && (method == "GET" || method == "HEAD")) {
                serveBootScript(method == "HEAD", outs)
                return
            }

            // Legacy /__paragrav_engine/* requires valid session cookie/header + allowed Origin.
            if (pathOnly.startsWith("/__paragrav_engine/")) {
                if (!isAuthorized(headers, target)) {
                    writeHttpError(outs, 401, "Unauthorized")
                    return
                }
                if (!isAllowedOrigin(headers)) {
                    writeHttpError(outs, 403, "Forbidden Origin")
                    return
                }
                val action = pathOnly.removePrefix("/__paragrav_engine/")
                val bodyBytes = readRequestBodyOr413(ins, headers, outs) ?: return
                handleEngineAction(action, bodyBytes, outs)
                return
            }

            val isApiOrProtected = pathOnly.startsWith("/api/") ||
                pathOnly == "/api" ||
                pathOnly.startsWith("/__oc_api/") ||
                pathOnly == "/__oc_api" ||
                pathOnly.startsWith("/__file_raw")

            if (isApiOrProtected) {
                if (!isAuthorized(headers, target)) {
                    writeHttpError(outs, 401, "Unauthorized")
                    return
                }
                if (!isAllowedOrigin(headers)) {
                    writeHttpError(outs, 403, "Forbidden Origin")
                    return
                }
            }

            val upstreamPath = when {
                pathOnly.startsWith("/__oc_api/") -> pathOnly.removePrefix("/__oc_api") + querySuffix
                pathOnly == "/__oc_api" -> if (querySuffix.isNotEmpty()) "/$querySuffix" else "/"
                pathOnly.startsWith("/__file_raw") -> "/file/content$querySuffix"
                else -> target
            }

            val isUpgrade = headers["upgrade"]?.equals("websocket", ignoreCase = true) == true
            val bodyBytes = readRequestBodyOr413(ins, headers, outs) ?: return
            if (upstreamPort <= 0) {
                writeHttpError(outs, 503, "OpenCode engine not ready")
                return
            }
            if (isUpgrade) {
                tunnelWebSocket(client, ins, outs, method, upstreamPath, headers)
            } else if (!isApiOrProtected && method == "GET") {
                forwardHtmlOrStatic(method, upstreamPath, headers, bodyBytes, outs)
            } else {
                forwardHttp(method, upstreamPath, headers, bodyBytes, outs)
            }
        } catch (t: Throwable) {
            Log.d(TAG, "handleClient error: ${t.message}")
        } finally {
            try { client.close() } catch (_: Throwable) {}
        }
    }

    private fun serveBootScript(headOnly: Boolean, outs: BufferedOutputStream) {
        val bytes = readAsset("web/opencode/__oc_android_boot.js")
            ?: readExtractedFile("opencode/__oc_android_boot.js")
        if (bytes == null) {
            writeHttpError(outs, 404, "Not Found")
            return
        }
        val resp = "HTTP/1.1 200 OK\r\n" +
            "Content-Type: application/javascript; charset=utf-8\r\n" +
            "Cache-Control: no-store\r\n" +
            "Content-Length: ${bytes.size}\r\n" +
            "Connection: close\r\n\r\n"
        outs.write(resp.toByteArray(Charsets.US_ASCII))
        if (!headOnly) outs.write(bytes)
        outs.flush()
    }

    private fun buildBootJson(): JSONObject {
        val defaultWs = resolveDefaultWorkspace()
        val savedWs = OpenCodePrefs.getActiveWorkspace(appContext).trim()
        val activeWs = resolveValidActiveWorkspace(savedWs, defaultWs)
        val staleWs = if (savedWs.isNotEmpty() && savedWs != activeWs && !File(savedWs).isDirectory) savedWs else ""
        val hostLocale = try {
            val lang = Locale.getDefault().language.lowercase(Locale.US)
            if (lang.isNotEmpty()) lang else "en"
        } catch (_: Throwable) {
            "en"
        }
        val mode = try {
            com.paragrav.theme.ThemePrefs.load(appContext)
        } catch (_: Throwable) {
            com.paragrav.theme.ThemeColors.MODE_SYSTEM
        }
        val sysDark = com.paragrav.theme.ThemeResolver.isSystemDark(appContext)
        val resolvedDark = com.paragrav.theme.ThemeResolver.isDark(mode, appContext)
        return JSONObject().apply {
            put("platform", "android")
            put("activeEngine", OpenCodePrefs.ENGINE_OPENCODE)
            put("useHttpEngineApi", true)
            put("appVersion", try { com.paragrav.BuildConfig.VERSION_NAME } catch (_: Throwable) { "" })
            put("workspaceRoot", activeWs)
            put("defaultWorkspace", defaultWs)
            put("activeWorkspace", activeWs)
            if (staleWs.isNotEmpty()) {
                put("fallbackFromWorkspace", staleWs)
            }
            put("recentWorkspaces", OpenCodePrefs.getRecentWorkspaces(appContext))
            put("hostTheme", resolveThemeName())
            put("systemTheme", if (sysDark) "dark" else "light")
            put("resolvedTheme", if (resolvedDark) "dark" else "light")
            put("hostLocale", hostLocale)
            put("capabilities", JSONObject().apply {
                put("mcpSync", true)
                put("handoff", true)
                put("skills", true)
                put("plugins", true)
                put("nativeSpa", true)
                put("aiModelsSync", true)
            })
            put("ambientTheme", resolveAmbientThemeJson())
        }
    }

    private fun resolveValidActiveWorkspace(savedWs: String, defaultWs: String): String {
        if (savedWs.isNotEmpty()) {
            val ensured = validateAndEnsureWorkspace(savedWs, defaultWs)
            if (ensured != null && ensured.isDirectory) {
                return ensured.absolutePath
            }
            OpenCodePrefs.setActiveWorkspace(appContext, defaultWs)
        }
        return defaultWs
    }

    private fun resolveDefaultWorkspace(): String {
        val docs = File("/storage/emulated/0/Documents")
        if (docs.isDirectory && docs.canWrite()) {
            val paragravDocs = File(docs, "Paragrav")
            if (paragravDocs.isDirectory && paragravDocs.canWrite()) {
                return paragravDocs.absolutePath
            }
            try {
                if ((paragravDocs.mkdirs() || paragravDocs.isDirectory) && paragravDocs.canWrite()) {
                    return paragravDocs.absolutePath
                }
            } catch (_: Throwable) {
            }
        }
        val projectsDir = runtime.getProjectsDir()
        try {
            if (!projectsDir.isDirectory) projectsDir.mkdirs()
        } catch (_: Throwable) {
        }
        return projectsDir.absolutePath
    }

    private fun resolveThemeName(): String {
        return try {
            val mode = com.paragrav.theme.ThemePrefs.load(appContext)
            when (mode) {
                com.paragrav.theme.ThemeColors.MODE_DARK -> "dark"
                com.paragrav.theme.ThemeColors.MODE_LIGHT -> "light"
                else -> "system"
            }
        } catch (_: Throwable) {
            "system"
        }
    }

    private fun resolveAmbientThemeJson(): JSONObject {
        return try {
            JSONObject(com.paragrav.theme.AmbientThemePrefs.load(appContext).toJson())
        } catch (_: Throwable) {
            JSONObject()
        }
    }

    private fun handleEngineAction(action: String, bodyBytes: ByteArray, outs: BufferedOutputStream) {
        var deferredSwitchTarget: String? = null
        val json = try {
            val req = parseBody(bodyBytes)
            when (action) {
                "status" -> JSONObject().put("ok", true).put("status", JSONObject(EngineManager.getStatusJson(appContext)))
                "switch" -> {
                    val requested = req.optString("engine", OpenCodePrefs.ENGINE_ANTIGRAVITY)
                    val target = if (requested == OpenCodePrefs.ENGINE_OPENCODE) {
                        OpenCodePrefs.ENGINE_OPENCODE
                    } else {
                        OpenCodePrefs.ENGINE_ANTIGRAVITY
                    }
                    if (target == OpenCodePrefs.ENGINE_OPENCODE && !OpenCodeInstaller.isBinaryInstalled(appContext)) {
                        JSONObject().put("ok", false).put("error", "OpenCode binary not installed")
                    } else {
                        deferredSwitchTarget = target
                        JSONObject().put("ok", true)
                    }
                }
                "ready" -> {
                    EngineManager.notifyUiReady()
                    JSONObject().put("ok", true)
                }
                "theme" -> {
                    val mode = req.optString("mode", "").trim().lowercase(Locale.US)
                    val visual = req.optString("visual", "").trim().lowercase(Locale.US)
                    EngineManager.notifyThemeChanged(mode, visual)
                    JSONObject().put("ok", true)
                }
                "openEngineSheet" -> {
                    EngineManager.notifyOpenEngineSheet()
                    JSONObject().put("ok", true)
                }
                "openAiModelsSheet" -> {
                    EngineManager.notifyOpenAiModelsSheet()
                    JSONObject().put("ok", true)
                }
                "aiSummary" -> handleAiSummaryAction()
                "install" -> JSONObject().put("ok", OpenCodeInstaller.installAsync(appContext, req.optString("url", ""), req.optString("sha256", ""), null))
                "cancel" -> {
                    OpenCodeInstaller.cancel()
                    JSONObject().put("ok", true)
                }
                "syncConfig" -> {
                    val ok = OpenCodeSupervisor.syncConfigForContext(appContext)
                    if (ok) reloadUpstreamAsync()
                    JSONObject().put("ok", ok)
                }
                "workspaces", "setWorkspace" -> handleWorkspacesAction(req)
                "importMcp" -> handleImportMcpAction()
                "readRules" -> handleReadRulesAction(req)
                "writeRules" -> handleWriteRulesAction(req)
                "listSkills" -> handleListSkillsAction()
                "saveSkill" -> handleSaveSkillAction(req)
                "saveHandoff" -> handleSaveHandoffAction(req)
                "readHandoff" -> handleReadHandoffAction()
                "listPlugins" -> handleListPluginsAction()
                "shellExec" -> JSONObject().put("ok", false).put("error", "Shell fallback unavailable on Android; use PTY")
                else -> JSONObject().put("ok", false).put("error", "Unknown action")
            }
        } catch (t: Throwable) {
            deferredSwitchTarget = null
            JSONObject().put("ok", false).put("error", t.message ?: "Engine action failed")
        }
        val bytes = json.toString().toByteArray(Charsets.UTF_8)
        val head = "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: ${bytes.size}\r\nConnection: close\r\n\r\n"
        outs.write(head.toByteArray(Charsets.US_ASCII))
        outs.write(bytes)
        outs.flush()
        deferredSwitchTarget?.let { target ->
            try {
                EngineManager.switchEngine(appContext, target)
            } catch (t: Throwable) {
                Log.w(TAG, "Deferred switchEngine($target) failed: ${t.message}")
            }
        }
    }

    private fun handleAiSummaryAction(): JSONObject {
        val cfg = try {
            com.paragrav.ai.AiModelManager.getConfig(appContext)
        } catch (_: Throwable) {
            JSONObject()
        }
        val hybrid = try {
            com.paragrav.oauth.OAuthTokenStore.hasToken(appContext)
        } catch (_: Throwable) {
            false
        }
        return OpenCodeConfigSync.formatAiSummary(cfg, hybrid)
    }

    fun reloadUpstreamAsync() {
        val port = upstreamPort
        val auth = upstreamAuth
        if (port <= 0 || !running.get()) return
        try {
            pool.execute {
                postUpstreamReload(port, auth, "/api/location/reload")
                postUpstreamReload(port, auth, "/instance/dispose")
            }
        } catch (_: Throwable) {
        }
    }

    private fun postUpstreamReload(port: Int, auth: String, path: String) {
        var conn: java.net.HttpURLConnection? = null
        try {
            conn = (java.net.URL("http://127.0.0.1:$port$path").openConnection(java.net.Proxy.NO_PROXY) as java.net.HttpURLConnection).apply {
                requestMethod = "POST"
                doOutput = true
                connectTimeout = 2000
                readTimeout = 4000
                setRequestProperty("Authorization", auth)
                setRequestProperty("Content-Type", "application/json")
                setRequestProperty("Accept", "application/json")
                instanceFollowRedirects = false
            }
            val body = "{}".toByteArray(Charsets.UTF_8)
            conn.outputStream.use { it.write(body) }
            val code = conn.responseCode
            val ct = conn.contentType.orEmpty().lowercase(Locale.US)
            Log.d(TAG, "Upstream reload $path -> HTTP $code ($ct)")
        } catch (t: Throwable) {
            Log.d(TAG, "Upstream reload $path skipped: ${t.message}")
        } finally {
            try { conn?.disconnect() } catch (_: Throwable) {}
        }
    }

    private fun activeWorkspaceDir(): File {
        val saved = OpenCodePrefs.getActiveWorkspace(appContext).trim()
        val base = if (saved.isNotEmpty()) File(saved) else File(resolveDefaultWorkspace())
        return base
    }

    private fun handleWorkspacesAction(req: JSONObject): JSONObject {
        val defaultDir = resolveDefaultWorkspace()
        if (req.has("path")) {
            val raw = req.optString("path", "").trim()
            val validated = validateAndEnsureWorkspace(raw, defaultDir)
                ?: return JSONObject().put("ok", false).put("error", "Invalid or disallowed workspace path")
            OpenCodePrefs.setActiveWorkspace(appContext, validated.absolutePath)
        }
        val active = OpenCodePrefs.getActiveWorkspace(appContext).ifEmpty { defaultDir }
        return JSONObject().apply {
            put("ok", true)
            put("active", active)
            put("defaultDir", defaultDir)
            put("recent", OpenCodePrefs.getRecentWorkspaces(appContext))
        }
    }

    private fun validateAndEnsureWorkspace(raw: String, defaultDir: String): File? {
        if (raw.isEmpty() || !raw.startsWith("/") || raw.contains("..") || raw.contains('\u0000')) return null
        val candidate = File(raw)
        val filesDir = appContext.filesDir.canonicalFile
        val docsDir = File("/storage/emulated/0/Documents")
        val canonicalParent = try { candidate.canonicalFile } catch (_: Throwable) { return null }
        val pathStr = canonicalParent.absolutePath
        val isOwn = pathStr == filesDir.absolutePath || pathStr.startsWith(filesDir.absolutePath + "/")
        val isDocs = pathStr == "/storage/emulated/0" ||
            (pathStr.startsWith("/storage/emulated/0/") && !pathStr.startsWith("/storage/emulated/0/Android/"))
        if (!isOwn && !isDocs) return null
        if (pathStr.startsWith("/system") || pathStr.startsWith("/proc") || pathStr.startsWith("/data/data")) return null
        if (candidate.exists()) {
            return if (candidate.isDirectory) canonicalParent else null
        }
        // Allow creating missing directories only under Documents or own filesDir
        val safeCreate = pathStr.startsWith(docsDir.absolutePath + "/") || isOwn
        if (!safeCreate) return null
        if (candidate.mkdirs() || candidate.isDirectory) return canonicalParent
        return if (defaultDir.isNotEmpty()) null else null
    }

    private fun handleImportMcpAction(): JSONObject {
        val ocFile = File(File(appContext.filesDir, ".config/opencode"), "opencode.json")
        val mcpFile = File(File(appContext.filesDir, ".gemini/config"), "mcp_config.json")
        val imported = OpenCodeConfigSync.importMcpFromOpenCode(ocFile, mcpFile)
        return JSONObject().apply {
            put("ok", true)
            put("imported", imported)
        }
    }

    private fun resolveAgentsMdFile(): File? {
        val ws = activeWorkspaceDir()
        val wsCanon = try { ws.canonicalFile } catch (_: Throwable) { return null }
        if (!wsCanon.isDirectory) return null
        val target = File(wsCanon, "AGENTS.md")
        val targetCanon = try { target.canonicalFile } catch (_: Throwable) { return null }
        if (targetCanon.parentFile?.absolutePath != wsCanon.absolutePath) return null
        return targetCanon
    }

    private fun handleReadRulesAction(req: JSONObject): JSONObject {
        val ws = activeWorkspaceDir()
        val file = resolveAgentsMdFile() ?: File(ws, "AGENTS.md")
        val content = if (file.isFile && file.length() <= MAX_RULES_BYTES) {
            try { file.readText(Charsets.UTF_8) } catch (_: Throwable) { "" }
        } else ""
        return JSONObject().apply {
            put("ok", true)
            put("path", file.absolutePath)
            put("content", content)
        }
    }

    private fun handleWriteRulesAction(req: JSONObject): JSONObject {
        val content = req.optString("content", "")
        if (content.toByteArray(Charsets.UTF_8).size > MAX_RULES_BYTES) {
            return JSONObject().put("ok", false).put("error", "AGENTS.md exceeds 256 KiB limit")
        }
        val file = resolveAgentsMdFile()
            ?: return JSONObject().put("ok", false).put("error", "Workspace directory unavailable")
        return try {
            file.writeText(content, Charsets.UTF_8)
            JSONObject().put("ok", true).put("path", file.absolutePath)
        } catch (t: Throwable) {
            JSONObject().put("ok", false).put("error", t.message ?: "Failed to write AGENTS.md")
        }
    }

    private fun openCodeSkillsRoot(): File = File(File(appContext.filesDir, ".config/opencode"), "skills")

    private fun paragravSkillsRoot(): File = File(File(appContext.filesDir, ".gemini/config"), "skills")

    private fun sanitizeSkillName(raw: String): String? {
        val clean = raw.trim()
        return if (SAFE_ID_REGEX.matches(clean)) clean else null
    }

    private fun handleListSkillsAction(): JSONObject {
        val ocSkills = ArrayList<JSONObject>()
        val ocRoot = openCodeSkillsRoot()
        val dirs = ocRoot.listFiles { f -> f.isDirectory }
        if (dirs != null) {
            for (d in dirs) {
                val safe = sanitizeSkillName(d.name) ?: continue
                val md = File(d, "SKILL.md")
                ocSkills.add(JSONObject().apply {
                    put("name", safe)
                    put("source", "opencode")
                    put("path", md.absolutePath)
                    put("exists", md.isFile)
                })
            }
        }
        val pgSkills = ArrayList<JSONObject>()
        val pgRoot = paragravSkillsRoot()
        val pgDirs = pgRoot.listFiles { f -> f.isDirectory }
        if (pgDirs != null) {
            for (d in pgDirs) {
                val safe = sanitizeSkillName(d.name) ?: continue
                pgSkills.add(JSONObject().apply {
                    put("name", safe)
                    put("source", "paragrav")
                })
            }
        }
        return JSONObject().apply {
            put("ok", true)
            put("openCodeSkills", JSONArray(ocSkills))
            put("paragravSkills", JSONArray(pgSkills))
        }
    }

    private fun handleSaveSkillAction(req: JSONObject): JSONObject {
        val safeName = sanitizeSkillName(req.optString("name", ""))
            ?: return JSONObject().put("ok", false).put("error", "Invalid skill name")
        val content = req.optString("content", "")
        if (content.toByteArray(Charsets.UTF_8).size > MAX_RULES_BYTES) {
            return JSONObject().put("ok", false).put("error", "Skill exceeds 256 KiB limit")
        }
        return try {
            val root = openCodeSkillsRoot().canonicalFile
            if (!root.exists()) root.mkdirs()
            val dir = File(root, safeName)
            if (!dir.exists()) dir.mkdirs()
            val dirCanon = dir.canonicalFile
            if (dirCanon.parentFile?.absolutePath != root.absolutePath) {
                return JSONObject().put("ok", false).put("error", "Invalid skill path")
            }
            val md = File(dirCanon, "SKILL.md")
            md.writeText(content, Charsets.UTF_8)
            JSONObject().put("ok", true).put("name", safeName).put("path", md.absolutePath)
        } catch (t: Throwable) {
            JSONObject().put("ok", false).put("error", t.message ?: "Failed to save skill")
        }
    }

    private fun handoffFile(): File = File(File(appContext.filesDir, ".paragrav/handoff"), "latest.json")

    private fun handleSaveHandoffAction(req: JSONObject): JSONObject {
        val markdown = req.optString("markdown", "")
        if (markdown.isEmpty()) {
            return JSONObject().put("ok", false).put("error", "Empty handoff payload")
        }
        if (markdown.toByteArray(Charsets.UTF_8).size > MAX_HANDOFF_BYTES) {
            return JSONObject().put("ok", false).put("error", "Handoff payload exceeds 128 KiB limit")
        }
        val payload = JSONObject().apply {
            put("source", req.optString("source", "opencode"))
            put("title", req.optString("title", "Untitled"))
            put("workspace", req.optString("workspace", activeWorkspaceDir().absolutePath))
            put("markdown", markdown)
            put("updatedAt", isoNow())
        }
        return try {
            val file = handoffFile()
            file.parentFile?.mkdirs()
            val tmp = File(file.parentFile, ".latest.json.tmp")
            tmp.writeText(payload.toString(2), Charsets.UTF_8)
            try {
                tmp.setReadable(false, false); tmp.setReadable(true, true)
                tmp.setWritable(false, false); tmp.setWritable(true, true)
                tmp.setExecutable(false, false)
            } catch (_: Throwable) {}
            if (file.exists()) file.delete()
            if (!tmp.renameTo(file)) {
                file.writeText(payload.toString(2), Charsets.UTF_8)
                tmp.delete()
            }
            JSONObject().put("ok", true).put("updatedAt", payload.getString("updatedAt"))
        } catch (t: Throwable) {
            JSONObject().put("ok", false).put("error", t.message ?: "Failed to save handoff")
        }
    }

    private fun handleReadHandoffAction(): JSONObject {
        val file = handoffFile()
        if (!file.isFile || file.length() > MAX_HANDOFF_BYTES * 2) {
            return JSONObject().put("ok", false).put("error", "No handoff context found")
        }
        return try {
            val parsed = JSONObject(file.readText(Charsets.UTF_8))
            JSONObject().apply {
                put("ok", true)
                put("source", parsed.optString("source", ""))
                put("title", parsed.optString("title", ""))
                put("workspace", parsed.optString("workspace", ""))
                put("markdown", parsed.optString("markdown", ""))
                put("updatedAt", parsed.optString("updatedAt", ""))
            }
        } catch (t: Throwable) {
            JSONObject().put("ok", false).put("error", t.message ?: "Failed to read handoff")
        }
    }

    private fun handleListPluginsAction(): JSONObject {
        val ocPlugins = ArrayList<String>()
        val cfgFile = File(File(appContext.filesDir, ".config/opencode"), "opencode.json")
        if (cfgFile.isFile && cfgFile.length() <= MAX_RULES_BYTES) {
            try {
                val arr = JSONObject(cfgFile.readText(Charsets.UTF_8)).optJSONArray("plugin")
                if (arr != null) {
                    for (i in 0 until arr.length()) {
                        val v = arr.optString(i, "").trim()
                        if (v.isNotEmpty()) ocPlugins.add(v)
                    }
                }
            } catch (_: Throwable) {}
        }
        val pgPlugins = ArrayList<String>()
        val pgRoot = File(File(appContext.filesDir, ".gemini/config"), "plugins")
        val dirs = pgRoot.listFiles { f -> f.isDirectory }
        if (dirs != null) {
            for (d in dirs) {
                val clean = d.name.trim()
                if (clean.isNotEmpty()) pgPlugins.add(clean)
            }
        }
        return JSONObject().apply {
            put("ok", true)
            put("openCodePlugins", JSONArray(ocPlugins))
            put("paragravPlugins", JSONArray(pgPlugins))
        }
    }

    private fun isoNow(): String {
        val fmt = SimpleDateFormat("yyyy-MM-dd'T'HH:mm:ss'Z'", Locale.US)
        fmt.timeZone = TimeZone.getTimeZone("UTC")
        return fmt.format(Date())
    }

    private fun parseBody(bodyBytes: ByteArray): JSONObject {
        if (bodyBytes.isEmpty()) return JSONObject()
        return try {
            JSONObject(String(bodyBytes, Charsets.UTF_8))
        } catch (_: Throwable) {
            JSONObject()
        }
    }

    private fun readAsset(path: String): ByteArray? = try {
        appContext.assets.open(path).use { it.readBytes() }
    } catch (_: Throwable) {
        null
    }

    private fun readExtractedFile(rel: String): ByteArray? {
        val f = File(runtime.getWebDir(), rel)
        if (!f.isFile) return null
        return try { f.readBytes() } catch (_: Throwable) { null }
    }

    private fun isAuthorized(headers: Map<String, String>, target: String): Boolean {
        val headerTok = headers["x-paragrav-oc-token"]?.trim()
        if (headerTok != null && constantTimeEquals(headerTok, sessionToken)) return true
        val cookie = headers["cookie"].orEmpty()
        val parts = cookie.split(';')
        for (p in parts) {
            val kv = p.trim()
            if (kv.startsWith("paragrav_oc_token=")) {
                if (constantTimeEquals(kv.removePrefix("paragrav_oc_token="), sessionToken)) return true
            }
        }
        val q = target.substringAfter('?', "")
        for (pair in q.split('&')) {
            if (pair.startsWith("oc_token=")) {
                val valEnc = pair.removePrefix("oc_token=")
                val decoded = try { java.net.URLDecoder.decode(valEnc, "UTF-8") } catch (_: Exception) { valEnc }
                if (constantTimeEquals(decoded, sessionToken)) return true
            }
        }
        return false
    }

    private fun isAllowedOrigin(headers: Map<String, String>): Boolean {
        val origin = headers["origin"] ?: return true
        val port = boundPort
        return origin == "http://127.0.0.1:$port" || origin == "http://localhost:$port"
    }

    private fun readRequestBodyOr413(
        ins: InputStream,
        headers: Map<String, String>,
        outs: BufferedOutputStream
    ): ByteArray? {
        val te = headers["transfer-encoding"]?.lowercase(Locale.US).orEmpty()
        if (te.contains("chunked")) {
            val out = ByteArrayOutputStream()
            val buf = ByteArray(8192)
            while (true) {
                val sizeLine = readLineCrLf(ins) ?: break
                val hex = sizeLine.substringBefore(';').trim()
                if (hex.isEmpty()) continue
                val chunkLen = hex.toIntOrNull(16) ?: break
                if (chunkLen <= 0) {
                    // consume trailing empty line / trailers
                    readLineCrLf(ins)
                    break
                }
                if (out.size().toLong() + chunkLen > MAX_BODY_BYTES) {
                    writeHttpError(outs, 413, "Payload Too Large")
                    return null
                }
                var remaining = chunkLen
                while (remaining > 0) {
                    val n = ins.read(buf, 0, minOf(remaining, buf.size))
                    if (n <= 0) return out.toByteArray()
                    out.write(buf, 0, n)
                    remaining -= n
                }
                readLineCrLf(ins)
            }
            return out.toByteArray()
        }
        val cl = headers["content-length"]?.toLongOrNull() ?: 0L
        if (cl > MAX_BODY_BYTES) {
            writeHttpError(outs, 413, "Payload Too Large")
            return null
        }
        if (cl <= 0L) return ByteArray(0)
        val out = ByteArray(cl.toInt())
        var off = 0
        while (off < out.size) {
            val n = ins.read(out, off, out.size - off)
            if (n <= 0) break
            off += n
        }
        return out
    }

    /**
     * Proxies a GET request for OpenCode's native v2 web SPA or static assets.
     * Strips Accept-Encoding so HTML responses arrive uncompressed, injects
     * Paragrav's OpenCode Android boot script on `text/html` documents, and
     * sets the `HttpOnly; SameSite=Strict` session cookie for `/api/...` calls.
     */
    private fun forwardHtmlOrStatic(
        method: String,
        upstreamPath: String,
        headers: Map<String, String>,
        body: ByteArray,
        outs: BufferedOutputStream
    ) {
        val sock = Socket("127.0.0.1", upstreamPort)
        try {
            sock.soTimeout = 30000
            val upOut = sock.getOutputStream()
            val sb = StringBuilder()
            sb.append("$method $upstreamPath HTTP/1.1\r\n")
            sb.append("Host: 127.0.0.1:$upstreamPort\r\n")
            sb.append("Authorization: $upstreamAuth\r\n")
            sb.append("Connection: close\r\n")
            for ((k, v) in headers) {
                if (k == "host" || k == "authorization" || k == "connection" ||
                    k == "cookie" || k == "content-length" || k == "accept-encoding"
                ) continue
                sb.append("$k: $v\r\n")
            }
            if (body.isNotEmpty()) sb.append("Content-Length: ${body.size}\r\n")
            sb.append("\r\n")
            upOut.write(sb.toString().toByteArray(Charsets.US_ASCII))
            if (body.isNotEmpty()) upOut.write(body)
            upOut.flush()

            val upIn = BufferedInputStream(sock.getInputStream())
            val status = readLineCrLf(upIn) ?: return
            val respHeaders = ArrayList<String>()
            var isHtml = false
            var isChunked = false
            while (true) {
                val l = readLineCrLf(upIn) ?: break
                if (l.isEmpty()) break
                val lower = l.lowercase(Locale.US)
                if (lower.startsWith("content-type:") && lower.contains("text/html")) {
                    isHtml = true
                }
                if (lower.startsWith("transfer-encoding:") && lower.contains("chunked")) {
                    isChunked = true
                    continue
                }
                if (lower.startsWith("transfer-encoding:") || lower.startsWith("connection:")) continue
                respHeaders.add(l)
            }

            if (!isHtml) {
                val outHead = StringBuilder()
                outHead.append(status).append("\r\n")
                for (h in respHeaders) {
                    if (isChunked && h.lowercase(Locale.US).startsWith("content-length:")) continue
                    outHead.append(h).append("\r\n")
                }
                outHead.append("Connection: close\r\n\r\n")
                outs.write(outHead.toString().toByteArray(Charsets.ISO_8859_1))
                outs.flush()
                if (isChunked) {
                    copyChunkedDecoded(upIn, outs)
                } else {
                    val buf = ByteArray(8192)
                    while (true) {
                        val n = upIn.read(buf)
                        if (n <= 0) break
                        outs.write(buf, 0, n)
                    }
                    outs.flush()
                }
                return
            }

            val rawBytes = if (isChunked) readChunkedDecoded(upIn) else upIn.readBytes()
            val injected = injectBootIntoHtml(String(rawBytes, Charsets.UTF_8), buildBootJson())
                .toByteArray(Charsets.UTF_8)
            val cookie = "paragrav_oc_token=$sessionToken; Path=/; HttpOnly; SameSite=Strict"

            val outHead = StringBuilder()
            outHead.append(status).append("\r\n")
            for (h in respHeaders) {
                val lower = h.lowercase(Locale.US)
                if (lower.startsWith("content-length:") ||
                    lower.startsWith("content-encoding:") ||
                    lower.startsWith("content-security-policy:") ||
                    lower.startsWith("set-cookie:") ||
                    lower.startsWith("cache-control:")
                ) continue
                outHead.append(h).append("\r\n")
            }
            outHead.append("Set-Cookie: ").append(cookie).append("\r\n")
            outHead.append("Cache-Control: no-store\r\n")
            outHead.append("Content-Length: ").append(injected.size).append("\r\n")
            outHead.append("Connection: close\r\n\r\n")
            outs.write(outHead.toString().toByteArray(Charsets.ISO_8859_1))
            outs.write(injected)
            outs.flush()
        } finally {
            try { sock.close() } catch (_: Throwable) {}
        }
    }

    private fun readChunkedDecoded(ins: InputStream): ByteArray {
        val out = ByteArrayOutputStream()
        copyChunkedDecoded(ins, out, flushPerChunk = false)
        return out.toByteArray()
    }

    private fun forwardHttp(
        method: String,
        upstreamPath: String,
        headers: Map<String, String>,
        body: ByteArray,
        outs: BufferedOutputStream
    ) {
        val sock = Socket("127.0.0.1", upstreamPort)
        try {
            sock.soTimeout = 0
            val upOut = sock.getOutputStream()
            val sb = StringBuilder()
            sb.append("$method $upstreamPath HTTP/1.1\r\n")
            sb.append("Host: 127.0.0.1:$upstreamPort\r\n")
            sb.append("Authorization: $upstreamAuth\r\n")
            sb.append("Connection: close\r\n")
            for ((k, v) in headers) {
                if (k == "host" || k == "authorization" || k == "connection" || k == "cookie" || k == "content-length" || k == "transfer-encoding") continue
                sb.append("$k: $v\r\n")
            }
            if (body.isNotEmpty()) sb.append("Content-Length: ${body.size}\r\n")
            sb.append("\r\n")
            upOut.write(sb.toString().toByteArray(Charsets.US_ASCII))
            if (body.isNotEmpty()) upOut.write(body)
            upOut.flush()

            val upIn = BufferedInputStream(sock.getInputStream())
            val respLine = readLineCrLf(upIn) ?: return
            val status = respLine
            val respHeaders = ArrayList<String>()
            var isChunked = false
            var isEventStream = false
            while (true) {
                val l = readLineCrLf(upIn) ?: break
                if (l.isEmpty()) break
                val lower = l.lowercase(Locale.US)
                if (lower.startsWith("transfer-encoding:") && lower.contains("chunked")) {
                    isChunked = true
                    continue
                }
                if (lower.startsWith("content-type:") && lower.contains("text/event-stream")) {
                    isEventStream = true
                }
                if (lower.startsWith("transfer-encoding:") || lower.startsWith("connection:")) continue
                respHeaders.add(l)
            }
            val outHead = StringBuilder()
            outHead.append(status).append("\r\n")
            for (h in respHeaders) {
                val lower = h.lowercase(Locale.US)
                if (isChunked && lower.startsWith("content-length:")) continue
                if (isEventStream && (lower.startsWith("cache-control:") || lower.startsWith("x-accel-buffering:"))) continue
                outHead.append(h).append("\r\n")
            }
            if (isEventStream) {
                outHead.append("Cache-Control: no-cache, no-transform\r\n")
                outHead.append("X-Accel-Buffering: no\r\n")
            }
            outHead.append("Connection: close\r\n\r\n")
            outs.write(outHead.toString().toByteArray(Charsets.ISO_8859_1))
            outs.flush()

            // Stream response chunks verbatim (flush per chunk so SSE events arrive immediately).
            if (isChunked) {
                copyChunkedDecoded(upIn, outs, flushPerChunk = true)
            } else {
                val buf = ByteArray(8192)
                while (true) {
                    val n = upIn.read(buf)
                    if (n <= 0) break
                    outs.write(buf, 0, n)
                    outs.flush()
                }
            }
        } finally {
            try { sock.close() } catch (_: Throwable) {}
        }
    }

    private fun tunnelWebSocket(
        client: Socket,
        clientIn: InputStream,
        clientOut: BufferedOutputStream,
        method: String,
        upstreamPath: String,
        headers: Map<String, String>
    ) {
        val up = Socket("127.0.0.1", upstreamPort)
        try {
            val upOut = up.getOutputStream()
            val sb = StringBuilder()
            sb.append("$method $upstreamPath HTTP/1.1\r\n")
            sb.append("Host: 127.0.0.1:$upstreamPort\r\n")
            sb.append("Authorization: $upstreamAuth\r\n")
            for ((k, v) in headers) {
                if (k == "host" || k == "authorization" || k == "origin") continue
                sb.append("$k: $v\r\n")
            }
            sb.append("Origin: http://127.0.0.1:$upstreamPort\r\n")
            sb.append("\r\n")
            upOut.write(sb.toString().toByteArray(Charsets.US_ASCII))
            upOut.flush()

            val tUp = Thread({
                try {
                    val buf = ByteArray(8192)
                    val upIn = up.getInputStream()
                    while (true) {
                        val n = upIn.read(buf)
                        if (n <= 0) break
                        clientOut.write(buf, 0, n)
                        clientOut.flush()
                    }
                } catch (_: Throwable) {
                }
            }, "OpenCodeWsUp")
            tUp.isDaemon = true
            tUp.start()

            try {
                val buf = ByteArray(8192)
                while (true) {
                    val n = clientIn.read(buf)
                    if (n <= 0) break
                    upOut.write(buf, 0, n)
                    upOut.flush()
                }
            } catch (_: Throwable) {
            }
            try { up.close() } catch (_: Throwable) {}
            tUp.interrupt()
        } finally {
            try { up.close() } catch (_: Throwable) {}
        }
    }

    private fun writeHttpError(outs: BufferedOutputStream, code: Int, msg: String) {
        val body = msg.toByteArray(Charsets.UTF_8)
        val head = "HTTP/1.1 $code Error\r\nContent-Type: text/plain\r\nContent-Length: ${body.size}\r\nConnection: close\r\n\r\n"
        outs.write(head.toByteArray(Charsets.US_ASCII))
        outs.write(body)
        outs.flush()
    }

    private fun readLineCrLf(ins: InputStream): String? {
        val sb = StringBuilder()
        var prev = -1
        while (true) {
            val c = ins.read()
            if (c < 0) return if (sb.isEmpty()) null else sb.toString()
            if (c == '\n'.code) {
                if (prev == '\r'.code && sb.isNotEmpty()) sb.setLength(sb.length - 1)
                return sb.toString()
            }
            sb.append(c.toChar())
            prev = c
        }
    }

    private fun constantTimeEquals(a: String, b: String): Boolean {
        if (a.isEmpty() || b.isEmpty()) return false
        return MessageDigest.isEqual(a.toByteArray(Charsets.UTF_8), b.toByteArray(Charsets.UTF_8))
    }

    private fun randomHex(bytes: Int): String {
        val b = ByteArray(bytes)
        SecureRandom().nextBytes(b)
        return b.joinToString("") { "%02x".format(it) }
    }

    companion object {
        private const val TAG = "OpenCodeEngineProxy"
        private const val MAX_BODY_BYTES = 64L * 1024L * 1024L
        private const val MAX_RULES_BYTES = 256L * 1024L
        private const val MAX_HANDOFF_BYTES = 128L * 1024L
        private val SAFE_ID_REGEX = Regex("^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$")

        private fun readLineCrLfStatic(ins: InputStream): String? {
            val sb = StringBuilder()
            var prev = -1
            while (true) {
                val c = ins.read()
                if (c < 0) return if (sb.isEmpty()) null else sb.toString()
                if (c == '\n'.code) {
                    if (prev == '\r'.code && sb.isNotEmpty()) sb.setLength(sb.length - 1)
                    return sb.toString()
                }
                sb.append(c.toChar())
                prev = c
            }
        }

        /**
         * Decodes HTTP `Transfer-Encoding: chunked` payloads. When [flushPerChunk] is true,
         * flushes [outs] immediately after every chunk so long-lived SSE streams (`/api/event`)
         * deliver AI response tokens without waiting in `BufferedOutputStream`.
         */
        @JvmStatic
        @JvmOverloads
        internal fun copyChunkedDecoded(
            ins: InputStream,
            outs: java.io.OutputStream,
            flushPerChunk: Boolean = true
        ) {
            val buf = ByteArray(8192)
            while (true) {
                val sizeLine = readLineCrLfStatic(ins) ?: break
                val hex = sizeLine.substringBefore(';').trim()
                if (hex.isEmpty()) continue
                val chunkLen = hex.toIntOrNull(16) ?: break
                if (chunkLen <= 0) break
                var remaining = chunkLen
                while (remaining > 0) {
                    val n = ins.read(buf, 0, minOf(remaining, buf.size))
                    if (n <= 0) {
                        if (flushPerChunk) outs.flush()
                        return
                    }
                    outs.write(buf, 0, n)
                    remaining -= n
                }
                // consume trailing CRLF after chunk payload
                readLineCrLfStatic(ins)
                if (flushPerChunk) outs.flush()
            }
            outs.flush()
        }

        /**
         * Injects Paragrav's OpenCode Android boot metadata and loader script
         * into OpenCode v2's HTML shell before SolidJS boots.
         */
        @JvmStatic
        internal fun injectBootIntoHtml(html: String, bootJson: JSONObject): String {
            val snippet = "<script>window.__PARAGRAV_OC_BOOT__=${bootJson};</script>" +
                "<script src=\"/__oc_android_boot.js\"></script>"
            val headClose = html.indexOf("</head>", ignoreCase = true)
            if (headClose >= 0) {
                return html.substring(0, headClose) + snippet + html.substring(headClose)
            }
            val headOpen = Regex("<head\\b[^>]*>", RegexOption.IGNORE_CASE).find(html)
            if (headOpen != null) {
                val pos = headOpen.range.last + 1
                return html.substring(0, pos) + snippet + html.substring(pos)
            }
            return snippet + html
        }
    }
}

package com.paragrav.oauth

import android.app.Activity
import android.content.Context
import android.util.Log
import com.paragrav.ai.AiModelManager
import com.paragrav.ai.AiProfileStore
import org.json.JSONArray
import org.json.JSONObject
import java.io.BufferedReader
import java.io.ByteArrayOutputStream
import java.io.File
import java.io.InputStreamReader
import java.net.InetAddress
import java.net.ServerSocket
import java.net.Socket
import java.net.URL
import java.net.URLDecoder
import java.net.URLEncoder
import java.nio.charset.StandardCharsets
import java.security.MessageDigest
import java.security.SecureRandom
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale
import java.util.TimeZone
import java.util.concurrent.atomic.AtomicBoolean
import javax.net.ssl.HttpsURLConnection

/**
 * Manages CommandCode account authentication for Paragrav:
 * - Browser loopback redirect sign-in (`https://commandcode.ai/studio/auth/cli?...&mode=redirect`)
 * - Automatic import from `~/.commandcode/auth.json` (used by CommandCode Android port & CLI)
 * - Manual API key validation via `GET https://api.commandcode.ai/v1/whoami`
 *
 * Credentials are stored inside [AiModelManager] as a `"commandcode"` BYOK profile so
 * failover, model discovery, and CloudCode hybrid proxy routing work uniformly.
 */
object CommandCodeAuthManager {

    private const val TAG = "CommandCodeAuth"
    const val DEFAULT_API_BASE_URL = "https://api.commandcode.ai"
    const val DEFAULT_STUDIO_BASE_URL = "https://commandcode.ai"
    const val WHOAMI_PATH = "/v1/whoami"
    const val GENERATE_PATH = "/v1/generate"
    const val MODELS_PATH = "/provider/v1/models?view=client"
    private const val MAX_CALLBACK_BYTES = 64 * 1024
    private const val LOGIN_TIMEOUT_MS = 3 * 60 * 1000L

    data class Credentials(
        val apiKey: String,
        val userId: String = "",
        val userName: String = "",
        val keyName: String = "",
        val authenticatedAt: String = "",
    )

    data class ValidationResult(
        val ok: Boolean,
        val userId: String = "",
        val userName: String = "",
        val email: String = "",
        val planId: String = "",
        val error: String = "",
    )

    @Volatile
    private var activeServer: ServerSocket? = null

    @Volatile
    private var activeCancelled = AtomicBoolean(false)

    @JvmStatic
    fun findLocalAuthFile(context: Context?): File? {
        val candidates = ArrayList<File>(4)
        val envHome = System.getenv("HOME")?.trim()
        if (!envHome.isNullOrEmpty()) {
            candidates.add(File(envHome, ".commandcode/auth.json"))
        }
        if (context != null) {
            val appFiles = context.applicationContext?.filesDir ?: context.filesDir
            candidates.add(File(appFiles, ".commandcode/auth.json"))
        }
        for (f in candidates) {
            if (f.isFile && f.canRead() && f.length() > 0L && f.length() < 256 * 1024L) {
                return f
            }
        }
        return null
    }

    @JvmStatic
    fun readLocalAuthFile(context: Context?): Credentials? {
        val file = findLocalAuthFile(context) ?: return null
        return try {
            val json = JSONObject(file.readText(StandardCharsets.UTF_8))
            val key = json.optString("apiKey", "").trim()
            if (key.isEmpty()) return null
            Credentials(
                apiKey = key,
                userId = json.optString("userId", "").trim(),
                userName = json.optString("userName", "").trim(),
                keyName = json.optString("keyName", "").trim(),
                authenticatedAt = json.optString("authenticatedAt", "").trim(),
            )
        } catch (e: Exception) {
            Log.w(TAG, "Failed to read CommandCode auth.json: ${e.message}")
            null
        }
    }

    @JvmStatic
    fun getConnectedProfile(context: Context?): AiProfileStore.ProfileSpec? {
        if (context == null) return null
        val specs = AiProfileStore.extractSpecs(AiModelManager.getConfig(context))
        return specs.firstOrNull {
            "commandcode".equals(it.providerId, ignoreCase = true) && it.apiKey.isNotEmpty()
        }
    }

    @JvmStatic
    fun buildLoginUrl(studioBaseUrl: String, port: Int, state: String): String {
        val base = AiProfileStore.trimTrailingSlashes(studioBaseUrl.ifBlank { DEFAULT_STUDIO_BASE_URL })
        val cb = URLEncoder.encode("http://127.0.0.1:$port/callback", "UTF-8")
        val st = URLEncoder.encode(state, "UTF-8")
        return "$base/studio/auth/cli?callback=$cb&state=$st&mode=redirect"
    }

    @JvmStatic
    fun validateApiKey(
        apiKey: String,
        apiBaseUrl: String = DEFAULT_API_BASE_URL,
    ): ValidationResult {
        val key = apiKey.trim()
        if (key.isEmpty()) return ValidationResult(ok = false, error = "API key cannot be empty")
        val base = AiProfileStore.trimTrailingSlashes(apiBaseUrl.ifBlank { DEFAULT_API_BASE_URL })
        var conn: HttpsURLConnection? = null
        return try {
            val url = URL("$base$WHOAMI_PATH")
            conn = (url.openConnection() as? HttpsURLConnection)
                ?: return ValidationResult(ok = false, error = "HTTPS connection required")
            conn.requestMethod = "GET"
            conn.connectTimeout = 8000
            conn.readTimeout = 10000
            conn.setRequestProperty("Content-Type", "application/json")
            conn.setRequestProperty("Authorization", "Bearer $key")
            conn.setRequestProperty("User-Agent", "cli")
            conn.setRequestProperty("x-command-code-version", "1.99.0")
            conn.setRequestProperty("x-cli-environment", "production")
            conn.setRequestProperty("x-cli-surface", "desktop")
            conn.setRequestProperty("x-cli-surface-version", "0.2.8")

            val status = conn.responseCode
            val stream = if (status in 200..299) conn.inputStream else conn.errorStream
            val body = stream?.bufferedReader(StandardCharsets.UTF_8)?.use { it.readText() } ?: ""
            if (status == 401 || status == 403) {
                return ValidationResult(ok = false, error = "CommandCode API key rejected (HTTP $status)")
            }
            if (status !in 200..299) {
                val preview = if (body.length > 140) body.take(140) + "..." else body
                return ValidationResult(ok = false, error = "CommandCode validation failed (HTTP $status): $preview")
            }
            val obj = JSONObject(body)
            val userObj = obj.optJSONObject("user")
            val orgObj = obj.optJSONObject("org")
            val userId = userObj?.optString("id", "").orEmpty().ifBlank { obj.optString("userId", obj.optString("id", "")) }
            val userName = userObj?.optString("name", "").orEmpty()
                .ifBlank { userObj?.optString("userName", "").orEmpty() }
                .ifBlank { obj.optString("userName", obj.optString("name", "")) }
            val email = userObj?.optString("email", "").orEmpty().ifBlank { obj.optString("email", "") }
            val planId = orgObj?.optString("planId", "").orEmpty().ifBlank { orgObj?.optString("plan", "").orEmpty() }
            ValidationResult(
                ok = true,
                userId = userId.trim(),
                userName = userName.trim(),
                email = email.trim(),
                planId = planId.trim(),
            )
        } catch (e: Exception) {
            ValidationResult(ok = false, error = e.message ?: "Network error")
        } finally {
            try {
                conn?.disconnect()
            } catch (_: Throwable) {
            }
        }
    }

    @JvmStatic
    fun saveCredentialsAsProfile(
        context: Context,
        creds: Credentials,
        enableByok: Boolean = true,
    ): Boolean {
        val displayName = if (creds.userName.isNotBlank()) {
            "CommandCode (${creds.userName})"
        } else {
            "CommandCode Account"
        }
        return AiModelManager.updateConfigLocked(context) { cfg ->
            val profiles = cfg.optJSONArray("profiles") ?: JSONArray().also { cfg.put("profiles", it) }
            val defaultModels = cfg.optJSONObject("providers")
                ?.optJSONObject("commandcode")
                ?.optJSONArray("models")
                ?: buildDefaultModelsArray()

            var updated = false
            for (i in 0 until profiles.length()) {
                val p = profiles.optJSONObject(i) ?: continue
                if ("commandcode".equals(p.optString("providerId", ""), ignoreCase = true)) {
                    p.put("name", displayName)
                    p.put("apiKey", creds.apiKey.trim())
                    p.put("baseUrl", DEFAULT_API_BASE_URL)
                    p.put("wireProtocol", "commandcode")
                    p.put("enabled", true)
                    if ((p.optJSONArray("models")?.length() ?: 0) == 0) {
                        p.put("models", defaultModels)
                    }
                    cfg.put("activeProfileId", p.optString("id", "prof_commandcode"))
                    updated = true
                    break
                }
            }
            if (!updated) {
                val newId = "prof_commandcode"
                val obj = JSONObject()
                obj.put("id", newId)
                obj.put("name", displayName)
                obj.put("providerId", "commandcode")
                obj.put("apiKey", creds.apiKey.trim())
                obj.put("baseUrl", DEFAULT_API_BASE_URL)
                obj.put("wireProtocol", "commandcode")
                obj.put("enabled", true)
                obj.put("priority", profiles.length())
                obj.put("customHeaders", JSONObject())
                obj.put("models", defaultModels)
                profiles.put(obj)
                cfg.put("activeProfileId", newId)
            }
            cfg.put("activeProvider", "commandcode")
            if (enableByok) {
                cfg.put("enabled", true)
            }
            cfg
        }
    }

    @JvmStatic
    fun disconnect(context: Context): Boolean {
        return AiModelManager.updateConfigLocked(context) { cfg ->
            val profiles = cfg.optJSONArray("profiles") ?: return@updateConfigLocked cfg
            val kept = JSONArray()
            var removedActive = false
            val activeId = cfg.optString("activeProfileId", "")
            for (i in 0 until profiles.length()) {
                val p = profiles.optJSONObject(i) ?: continue
                if ("commandcode".equals(p.optString("providerId", ""), ignoreCase = true)) {
                    if (p.optString("id", "") == activeId) removedActive = true
                    continue
                }
                kept.put(p)
            }
            cfg.put("profiles", kept)
            if (removedActive) {
                cfg.put("activeProfileId", if (kept.length() > 0) kept.optJSONObject(0)?.optString("id", "") ?: "" else "")
            }
            cfg
        }
    }

    @JvmStatic
    fun importFromLocalAuthFile(
        context: Context,
        validateOnline: Boolean = true,
    ): Pair<Credentials?, String?> {
        val creds = readLocalAuthFile(context)
            ?: return Pair(null, "No ~/.commandcode/auth.json found. Sign in via browser or paste an API key.")
        if (validateOnline) {
            val res = validateApiKey(creds.apiKey)
            if (!res.ok) {
                return Pair(null, res.error)
            }
            val enriched = creds.copy(
                userId = creds.userId.ifBlank { res.userId },
                userName = creds.userName.ifBlank { res.userName.ifBlank { res.email } },
                authenticatedAt = creds.authenticatedAt.ifBlank { nowIsoUtc() },
            )
            saveCredentialsAsProfile(context, enriched, enableByok = true)
            return Pair(enriched, null)
        }
        saveCredentialsAsProfile(context, creds, enableByok = true)
        return Pair(creds, null)
    }

    @JvmStatic
    fun cancelBrowserLogin() {
        activeCancelled.set(true)
        try {
            activeServer?.close()
        } catch (_: Throwable) {
        }
        activeServer = null
    }

    /**
     * Starts an ephemeral loopback callback listener on `127.0.0.1:0`, opens
     * CommandCode's browser sign-in page, validates the returned key via `/v1/whoami`,
     * and persists it as a `"commandcode"` profile in [AiModelManager].
     */
    @JvmStatic
    fun beginBrowserLogin(
        activity: Activity,
        onComplete: (Credentials?, String?) -> Unit,
    ) {
        cancelBrowserLogin()
        val cancelled = AtomicBoolean(false)
        activeCancelled = cancelled
        val appCtx = activity.applicationContext ?: activity

        val worker = Thread({
            var server: ServerSocket? = null
            try {
                val state = randomHexState()
                server = ServerSocket(0, 8, InetAddress.getByName("127.0.0.1"))
                server.soTimeout = LOGIN_TIMEOUT_MS.toInt()
                activeServer = server

                val port = server.localPort
                val loginUrl = buildLoginUrl(DEFAULT_STUDIO_BASE_URL, port, state)

                activity.runOnUiThread {
                    if (!cancelled.get()) {
                        val opened = CustomTabLauncher().openInBrowser(activity, loginUrl)
                        if (!opened) {
                            cancelBrowserLogin()
                            onComplete(null, "Could not open browser for CommandCode login.")
                        }
                    }
                }

                var resultCreds: Credentials? = null
                var resultError: String? = null
                val deadline = System.currentTimeMillis() + LOGIN_TIMEOUT_MS

                while (!cancelled.get() && resultCreds == null && resultError == null) {
                    val remaining = (deadline - System.currentTimeMillis()).toInt()
                    if (remaining <= 0) {
                        resultError = "CommandCode sign-in timed out."
                        break
                    }
                    server.soTimeout = remaining
                    val socket = try {
                        server.accept()
                    } catch (e: Exception) {
                        if (cancelled.get()) return@Thread
                        resultError = "CommandCode sign-in cancelled or timed out."
                        break
                    }
                    socket.use { sock ->
                        val outcome = handleCallbackConnection(sock, state)
                        if (outcome.first != null) {
                            resultCreds = outcome.first
                        } else if (outcome.second != null) {
                            resultError = outcome.second
                        }
                    }
                }

                if (cancelled.get()) return@Thread
                if (resultCreds != null) {
                    val validated = validateApiKey(resultCreds.apiKey)
                    if (!validated.ok) {
                        onComplete(null, validated.error)
                        return@Thread
                    }
                    val finalCreds = resultCreds.copy(
                        userId = resultCreds.userId.ifBlank { validated.userId },
                        userName = resultCreds.userName.ifBlank { validated.userName.ifBlank { validated.email } },
                    )
                    saveCredentialsAsProfile(appCtx, finalCreds, enableByok = true)
                    onComplete(finalCreds, null)
                } else {
                    onComplete(null, resultError ?: "CommandCode sign-in failed.")
                }
            } catch (e: Exception) {
                if (!cancelled.get()) {
                    onComplete(null, e.message ?: "CommandCode sign-in failed.")
                }
            } finally {
                try {
                    server?.close()
                } catch (_: Throwable) {
                }
                if (activeServer === server) {
                    activeServer = null
                }
            }
        }, "CommandCodeLoginLoopback")
        worker.isDaemon = true
        worker.start()
    }

    private fun handleCallbackConnection(socket: Socket, expectedState: String): Pair<Credentials?, String?> {
        return try {
            socket.soTimeout = 10_000
            val input = socket.getInputStream()
            val headerBytes = ByteArrayOutputStream()
            var prev = -1
            var prev2 = -1
            var prev3 = -1
            while (headerBytes.size() < 16 * 1024) {
                val b = input.read()
                if (b < 0) break
                headerBytes.write(b)
                if (prev3 == '\r'.code && prev2 == '\n'.code && prev == '\r'.code && b == '\n'.code) {
                    break
                }
                prev3 = prev2
                prev2 = prev
                prev = b
            }
            val rawHeaders = headerBytes.toString(StandardCharsets.UTF_8.name())
            val lines = rawHeaders.split("\r\n")
            if (lines.isEmpty()) return Pair(null, null)
            val reqParts = lines[0].split(" ")
            if (reqParts.size < 2) return Pair(null, null)
            val method = reqParts[0].uppercase(Locale.US)
            val path = reqParts[1].substringBefore("?")

            val headers = HashMap<String, String>()
            for (i in 1 until lines.size) {
                val line = lines[i]
                val colon = line.indexOf(':')
                if (colon > 0) {
                    headers[line.substring(0, colon).trim().lowercase(Locale.US)] =
                        line.substring(colon + 1).trim()
                }
            }

            val origin = headers["origin"].orEmpty()
            val corsOrigin = if (origin == "https://commandcode.ai" ||
                origin == "https://staging.commandcode.ai" ||
                origin == "http://localhost:3000"
            ) {
                origin
            } else {
                "https://commandcode.ai"
            }

            if (method == "OPTIONS") {
                val pna = if (headers["access-control-request-private-network"] == "true") {
                    "Access-Control-Allow-Private-Network: true\r\n"
                } else {
                    ""
                }
                val resp = "HTTP/1.1 204 No Content\r\n" +
                    "Access-Control-Allow-Origin: $corsOrigin\r\n" +
                    "Access-Control-Allow-Methods: GET, POST, OPTIONS\r\n" +
                    "Access-Control-Allow-Headers: Content-Type\r\n" +
                    pna +
                    "Connection: close\r\n\r\n"
                socket.getOutputStream().write(resp.toByteArray(StandardCharsets.UTF_8))
                socket.getOutputStream().flush()
                return Pair(null, null)
            }

            if (path != "/callback") {
                writeHttp(socket, 404, "application/json", """{"success":false,"error":"Not found"}""", corsOrigin)
                return Pair(null, null)
            }
            if (method != "POST") {
                writeHttp(
                    socket,
                    405,
                    "text/html; charset=utf-8",
                    callbackHtml("Return to Paragrav", "This page completes CommandCode login automatically.", false),
                    corsOrigin,
                )
                return Pair(null, null)
            }

            val contentLength = headers["content-length"]?.toIntOrNull() ?: 0
            if (contentLength > MAX_CALLBACK_BYTES) {
                writeHttp(socket, 413, "application/json", """{"success":false,"error":"Payload too large"}""", corsOrigin)
                return Pair(null, null)
            }
            val bodyBuf = ByteArray(contentLength.coerceAtLeast(0))
            var readTotal = 0
            while (readTotal < bodyBuf.size) {
                val n = input.read(bodyBuf, readTotal, bodyBuf.size - readTotal)
                if (n < 0) break
                readTotal += n
            }
            val body = String(bodyBuf, 0, readTotal, StandardCharsets.UTF_8)
            val contentType = headers["content-type"].orEmpty().substringBefore(";").trim().lowercase(Locale.US)
            val isForm = contentType == "application/x-www-form-urlencoded"

            val fields = HashMap<String, String>()
            if (isForm) {
                for (pair in body.split("&")) {
                    val eq = pair.indexOf('=')
                    if (eq > 0) {
                        val k = URLDecoder.decode(pair.substring(0, eq), "UTF-8")
                        val v = URLDecoder.decode(pair.substring(eq + 1), "UTF-8")
                        fields[k] = v
                    }
                }
            } else {
                val obj = JSONObject(body)
                val keys = obj.keys()
                while (keys.hasNext()) {
                    val k = keys.next()
                    fields[k] = obj.optString(k, "")
                }
            }

            val cbState = fields["state"].orEmpty()
            if (!constantTimeEquals(cbState, expectedState)) {
                if (isForm) {
                    writeHttp(socket, 403, "text/html; charset=utf-8", callbackHtml("Invalid state", "Restart sign-in from Paragrav.", false), corsOrigin)
                } else {
                    writeHttp(socket, 403, "application/json", """{"success":false,"error":"Invalid state token"}""", corsOrigin)
                }
                return Pair(null, null)
            }

            val errCode = fields["error"].orEmpty()
            if (errCode.isNotEmpty()) {
                val msg = fields["error_description"].orEmpty().ifBlank { errCode }
                if (isForm) {
                    writeHttp(socket, 200, "text/html; charset=utf-8", callbackHtml("Sign-in cancelled", msg, false), corsOrigin)
                } else {
                    writeHttp(socket, 200, "application/json", """{"success":true}""", corsOrigin)
                }
                return Pair(null, msg)
            }

            val apiKey = fields["apiKey"].orEmpty().trim()
            if (apiKey.isEmpty()) {
                if (isForm) {
                    writeHttp(socket, 400, "text/html; charset=utf-8", callbackHtml("Missing API key", "Required parameters are missing.", false), corsOrigin)
                } else {
                    writeHttp(socket, 400, "application/json", """{"success":false,"error":"Missing apiKey"}""", corsOrigin)
                }
                return Pair(null, null)
            }

            val creds = Credentials(
                apiKey = apiKey,
                userId = fields["userId"].orEmpty().trim(),
                userName = fields["userName"].orEmpty().trim(),
                keyName = fields["keyName"].orEmpty().trim(),
                authenticatedAt = nowIsoUtc(),
            )
            if (isForm) {
                val label = creds.userName.ifBlank { "your CommandCode account" }
                writeHttp(
                    socket,
                    200,
                    "text/html; charset=utf-8",
                    callbackHtml("Signed in to CommandCode", "Connected as $label. You can return to Paragrav now.", true),
                    corsOrigin,
                )
            } else {
                writeHttp(socket, 200, "application/json", """{"success":true}""", corsOrigin)
            }
            Pair(creds, null)
        } catch (e: Exception) {
            Log.w(TAG, "Callback handling error: ${e.message}")
            Pair(null, null)
        }
    }

    private fun writeHttp(socket: Socket, status: Int, contentType: String, body: String, corsOrigin: String) {
        val bytes = body.toByteArray(StandardCharsets.UTF_8)
        val reason = when (status) {
            200 -> "OK"
            400 -> "Bad Request"
            403 -> "Forbidden"
            404 -> "Not Found"
            405 -> "Method Not Allowed"
            413 -> "Payload Too Large"
            else -> "Error"
        }
        val header = "HTTP/1.1 $status $reason\r\n" +
            "Content-Type: $contentType\r\n" +
            "Content-Length: ${bytes.size}\r\n" +
            "Access-Control-Allow-Origin: $corsOrigin\r\n" +
            "Access-Control-Allow-Methods: GET, POST, OPTIONS\r\n" +
            "Access-Control-Allow-Headers: Content-Type\r\n" +
            "Cache-Control: no-store\r\n" +
            "Connection: close\r\n\r\n"
        val out = socket.getOutputStream()
        out.write(header.toByteArray(StandardCharsets.UTF_8))
        out.write(bytes)
        out.flush()
    }

    private fun callbackHtml(title: String, msg: String, ok: Boolean): String {
        val dot = if (ok) "#22c55e" else "#ef4444"
        fun esc(s: String) = s.replace("&", "&amp;").replace("<", "&lt;").replace(">", "&gt;")
        return "<!doctype html><html><head><meta charset=\"utf-8\"><title>${esc(title)}</title>" +
            "<style>body{font-family:system-ui,sans-serif;background:#0f0f12;color:#f4f4f5;display:flex;align-items:center;justify-content:center;min-height:100vh;margin:0;padding:24px}" +
            ".card{max-width:420px;width:100%;background:#18181b;border:1px solid #27272a;border-radius:16px;padding:28px;text-align:center}" +
            ".dot{width:12px;height:12px;border-radius:999px;background:$dot;display:inline-block;margin-bottom:12px}" +
            "h1{font-size:20px;margin:0 0 8px}p{font-size:14px;color:#a1a1aa;margin:0;line-height:1.5}</style></head>" +
            "<body><div class=\"card\"><span class=\"dot\"></span><h1>${esc(title)}</h1><p>${esc(msg)}</p></div></body></html>"
    }

    private fun constantTimeEquals(a: String, b: String): Boolean {
        return MessageDigest.isEqual(
            a.toByteArray(StandardCharsets.UTF_8),
            b.toByteArray(StandardCharsets.UTF_8),
        )
    }

    private fun randomHexState(): String {
        val bytes = ByteArray(16)
        SecureRandom().nextBytes(bytes)
        val sb = StringBuilder(32)
        for (b in bytes) {
            sb.append(String.format(Locale.US, "%02x", b))
        }
        return sb.toString()
    }

    private fun nowIsoUtc(): String {
        val fmt = SimpleDateFormat("yyyy-MM-dd'T'HH:mm:ss'Z'", Locale.US)
        fmt.timeZone = TimeZone.getTimeZone("UTC")
        return fmt.format(Date())
    }

    fun buildDefaultModelsArray(): JSONArray {
        val arr = JSONArray()
        fun add(id: String, name: String, thinking: Boolean, ctx: Int, outTok: Int) {
            arr.put(
                JSONObject()
                    .put("modelId", id)
                    .put("displayName", name)
                    .put("supportsThinking", thinking)
                    .put("enabled", true)
                    .put("maxTokens", ctx)
                    .put("maxOutputTokens", outTok),
            )
        }
        add("deepseek/deepseek-v4.1-flash", "DeepSeek V4.1 Flash", true, 1048576, 32768)
        add("deepseek/deepseek-v4-pro", "DeepSeek V4 Pro", true, 1048576, 32768)
        add("moonshotai/Kimi-K3.1-Pro", "Kimi K3.1 Pro", true, 1048576, 32768)
        add("z-ai/glm-5.3-flash", "GLM-5.3 Flash", true, 1048576, 32768)
        add("claude-sonnet-5-5", "Claude Sonnet 5.5", true, 1048576, 32768)
        add("gpt-6.2-sol", "GPT-6.2 Sol", true, 1048576, 32768)
        return arr
    }
}

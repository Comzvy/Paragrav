package com.paragrav.oauth

import android.app.Activity
import android.content.Context
import android.util.Log
import com.paragrav.ai.AiModelManager
import com.paragrav.ai.AiProfileStore
import com.paragrav.ai.CloudCodeHybridProxy
import com.paragrav.core.CoreRuntimeState
import com.paragrav.core.CoreServerService
import org.json.JSONArray
import org.json.JSONObject
import java.io.ByteArrayOutputStream
import java.io.File
import java.io.InputStream
import java.net.HttpURLConnection
import java.net.URL
import java.nio.charset.StandardCharsets
import java.security.MessageDigest
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale
import java.util.TimeZone
import java.util.concurrent.atomic.AtomicBoolean
import javax.net.ssl.HttpsURLConnection

/**
 * Manages OpenCode account authentication for Paragrav:
 * - Direct Console API key entry (`OPENCODE_API_KEY`) validated via `GET /inference/v1/models`
 * - Open Console browser launch (`https://opencode.ai/console`)
 * - Automatic import from `~/.local/share/opencode/auth.json` (v1 keyed & flat formats)
 *
 * Credentials are stored inside [AiModelManager] as an `"opencode"` BYOK profile so
 * failover, model discovery, and OpenAI-compatible CloudCode hybrid proxy routing work uniformly.
 */
object OpenCodeAuthManager {

    private const val TAG = "OpenCodeAuth"
    private const val MAX_AUTH_RESPONSE_BYTES = 1024 * 1024
    const val DEFAULT_API_BASE_URL = "https://opencode.ai/inference/openai/v1"
    const val DEFAULT_MODELS_URL = "https://opencode.ai/inference/v1/models"
    const val DEFAULT_CONSOLE_URL = "https://opencode.ai/console"

    data class Credentials(
        val apiKey: String,
        val email: String = "",
        val userId: String = "",
        val userName: String = "",
        val keyName: String = "",
        val authenticatedAt: String = "",
    )

    data class ValidationResult(
        val ok: Boolean,
        val email: String = "",
        val error: String = "",
    )

    data class Account(
        val id: String,
        val name: String,
        val email: String = "",
        val userId: String = "",
        val keyName: String = "",
        val authenticatedAt: String = "",
        val active: Boolean = false,
        val enabled: Boolean = true,
        val priority: Int = 0,
    )

    @Volatile
    private var browserLoginInProgress: AtomicBoolean = AtomicBoolean(false)

    @JvmStatic
    fun findLocalAuthFile(context: Context?): File? {
        val candidates = ArrayList<File>(6)
        val xdgData = System.getenv("XDG_DATA_HOME")?.trim()
        if (!xdgData.isNullOrEmpty()) {
            candidates.add(File(xdgData, "opencode/auth.json"))
        }
        val envHome = System.getenv("HOME")?.trim()
        if (!envHome.isNullOrEmpty()) {
            candidates.add(File(envHome, ".local/share/opencode/auth.json"))
        }
        if (context != null) {
            val appFiles = context.applicationContext?.filesDir ?: context.filesDir
            candidates.add(File(appFiles, ".local/share/opencode/auth.json"))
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
            fun readKey(obj: JSONObject): String {
                val direct = obj.optString("apiKey", "").trim()
                if (direct.isNotEmpty()) return direct
                for (providerKey in arrayOf("opencode", "opencode-zen", "opencode-go", "opencode-zen-mobile")) {
                    val entry = obj.optJSONObject(providerKey) ?: continue
                    val key = entry.optString("key", "").trim().ifEmpty { entry.optString("apiKey", "").trim() }
                    if (key.isNotEmpty()) return key
                }
                val keys = obj.keys()
                while (keys.hasNext()) {
                    val name = keys.next()
                    if (!name.lowercase(Locale.US).contains("opencode")) continue
                    val entry = obj.optJSONObject(name) ?: continue
                    val key = entry.optString("key", "").trim().ifEmpty { entry.optString("apiKey", "").trim() }
                    if (key.isNotEmpty()) return key
                }
                return ""
            }
            val key = readKey(json)
            if (key.isEmpty()) return null
            Credentials(
                apiKey = key,
                email = json.optString("email", "").trim(),
                userId = json.optString("userId", json.optString("id", "")).trim(),
                userName = json.optString("userName", json.optString("name", "")).trim(),
                keyName = json.optString("keyName", "").trim(),
                authenticatedAt = json.optString("authenticatedAt", "").trim(),
            )
        } catch (e: Exception) {
            Log.w(TAG, "Failed to read OpenCode auth.json: ${e.message}")
            null
        }
    }

    /** Returns the currently active OpenCode profile (or first connected profile). */
    @JvmStatic
    fun getConnectedProfile(context: Context?): AiProfileStore.ProfileSpec? {
        if (context == null) return null
        val cfg = AiModelManager.getConfig(context)
        val specs = AiProfileStore.extractSpecs(cfg).filter {
            "opencode".equals(it.providerId, ignoreCase = true) && it.apiKey.isNotEmpty()
        }
        if (specs.isEmpty()) return null
        val activeId = cfg.optString("activeProfileId", "")
        return specs.firstOrNull { it.id == activeId } ?: specs.first()
    }

    /** Returns all saved OpenCode accounts, ordered by priority. */
    @JvmStatic
    fun getSavedAccounts(context: Context?): List<Account> {
        if (context == null) return emptyList()
        val cfg = AiModelManager.getConfig(context)
        val activeId = cfg.optString("activeProfileId", "")
        val activeProvider = cfg.optString("activeProvider", "")
        val hybridActive = !"opencode".equals(activeProvider, ignoreCase = true) ||
            activeId.isEmpty()
        val out = ArrayList<Account>()
        for (spec in AiProfileStore.extractSpecs(cfg)) {
            if (!"opencode".equals(spec.providerId, ignoreCase = true) || spec.apiKey.isEmpty()) continue
            val raw = spec.rawJson ?: JSONObject()
            val userId = raw.optString("openCodeUserId", raw.optString("userId", "")).trim()
            val email = raw.optString("openCodeEmail", raw.optString("email", "")).trim()
            val keyName = raw.optString("openCodeKeyName", "").trim()
            val authAt = raw.optString("openCodeAuthenticatedAt", "").trim()
            out.add(
                Account(
                    id = spec.id,
                    name = spec.name.ifBlank { "OpenCode Account" },
                    email = email,
                    userId = userId,
                    keyName = keyName,
                    authenticatedAt = authAt,
                    active = spec.id == activeId && !hybridActive,
                    enabled = spec.enabled,
                    priority = spec.priority,
                ),
            )
        }
        out.sortBy { it.priority }
        return out
    }

    @JvmStatic
    fun getAccountsStatusJson(context: Context?): String {
        val root = JSONObject()
        try {
            val accounts = getSavedAccounts(context)
            val active = accounts.firstOrNull { it.active }
            root.put("ok", true)
            root.put("activeAccountId", active?.id ?: "")
            root.put("activeAccountName", active?.name ?: "")
            root.put("connected", active != null)
            root.put("signedIn", active != null)
            root.put("hasLocalAuthFile", findLocalAuthFile(context) != null)
            root.put("loginInProgress", browserLoginInProgress.get())
            val arr = JSONArray()
            for (a in accounts) {
                arr.put(
                    JSONObject()
                        .put("id", a.id)
                        .put("name", a.name)
                        .put("email", a.email)
                        .put("userId", a.userId)
                        .put("keyName", a.keyName)
                        .put("authenticatedAt", a.authenticatedAt)
                        .put("active", a.active)
                        .put("enabled", a.enabled)
                        .put("priority", a.priority),
                )
            }
            root.put("accounts", arr)
        } catch (e: Exception) {
            try {
                root.put("ok", false)
                root.put("error", e.message ?: "Failed to load OpenCode accounts")
            } catch (_: Exception) {
            }
        }
        return root.toString()
    }

    private fun ensureOpenCodeModels(cfg: JSONObject): JSONArray {
        return cfg.optJSONObject("providers")
            ?.optJSONObject("opencode")
            ?.optJSONArray("models")
            ?: buildDefaultModelsArray()
    }

    private fun normalizeOpenCodeEmail(rawEmail: String?, userName: String?, userId: String?, apiKey: String): String {
        val email = rawEmail?.trim().orEmpty()
        if (email.isNotEmpty()) return email
        val name = userName?.trim().orEmpty()
        if (name.contains("@")) return name
        val snapshot = if (apiKey.isNotBlank()) {
            val bytes = MessageDigest.getInstance("SHA-256")
                .digest(apiKey.trim().toByteArray(StandardCharsets.UTF_8))
            bytes.take(6).joinToString("") { String.format(Locale.US, "%02x", it) }
        } else {
            userId?.trim().orEmpty().ifEmpty { "account" }
        }
        return "oc-$snapshot"
    }

    private fun findMatchingOpenCodeProfile(
        profiles: JSONArray,
        creds: Credentials,
        email: String,
        userId: String,
    ): JSONObject? {
        val apiKey = creds.apiKey.trim()
        var firstLegacy: JSONObject? = null
        for (i in 0 until profiles.length()) {
            val p = profiles.optJSONObject(i) ?: continue
            if (!"opencode".equals(p.optString("providerId", ""), ignoreCase = true)) continue
            if (p.has("openCodeUserId") || p.has("openCodeEmail")) {
                val pUser = p.optString("openCodeUserId", "").trim()
                val pEmail = p.optString("openCodeEmail", "").trim()
                if ((userId.isNotEmpty() && pUser == userId) ||
                    (email.isNotEmpty() && pEmail.equals(email, ignoreCase = true))
                ) {
                    return p
                }
            } else {
                if (firstLegacy == null) firstLegacy = p
                if (p.optString("apiKey", "").trim() == apiKey) return p
            }
        }
        return firstLegacy
    }

    /** Saves or updates an OpenCode account profile and makes it active. */
    @JvmStatic
    fun saveCredentialsAsProfile(
        context: Context,
        creds: Credentials,
        enableByok: Boolean = true,
        emailOverride: String? = null,
        userIdOverride: String? = null,
        keyNameOverride: String? = null,
        displayNameOverride: String? = null,
    ): Boolean {
        val resolvedUserId = userIdOverride?.trim().orEmpty().ifBlank { creds.userId.trim() }
        val resolvedEmail = emailOverride?.trim().orEmpty().ifBlank { creds.email.trim() }
        val identityKey = normalizeOpenCodeEmail(resolvedEmail, creds.userName, resolvedUserId, creds.apiKey)
        val resolvedUserName = creds.userName.trim().ifBlank {
            if (identityKey.isNotEmpty() && !identityKey.startsWith("oc-")) identityKey else ""
        }
        val displayName = displayNameOverride?.trim().orEmpty().ifBlank {
            if (resolvedEmail.isNotBlank()) {
                "OpenCode ($resolvedEmail)"
            } else if (resolvedUserName.isNotBlank()) {
                "OpenCode ($resolvedUserName)"
            } else {
                "OpenCode Account"
            }
        }
        val resolvedKeyName = keyNameOverride?.trim().orEmpty().ifBlank { creds.keyName.trim() }
        val authAt = creds.authenticatedAt.trim().ifBlank { nowIsoUtc() }

        return AiModelManager.updateConfigLocked(context) { cfg ->
            val profiles = cfg.optJSONArray("profiles") ?: JSONArray().also { cfg.put("profiles", it) }
            val defaultModels = ensureOpenCodeModels(cfg)
            val matched = findMatchingOpenCodeProfile(profiles, creds, identityKey, resolvedUserId)
            val target: JSONObject
            if (matched != null) {
                target = matched
            } else {
                val profileId = "prof_opencode_" + Integer.toHexString(identityKey.hashCode())
                var uniqueId = profileId
                var suffix = 1
                while (findProfileById(profiles, uniqueId) != null) {
                    uniqueId = "${profileId}_$suffix"
                    suffix += 1
                }
                target = JSONObject().apply {
                    put("id", uniqueId)
                    put("priority", profiles.length())
                    put("customHeaders", JSONObject())
                    put("models", defaultModels)
                    put("enabled", true)
                }
                profiles.put(target)
            }
            target.put("name", displayName)
            target.put("providerId", "opencode")
            target.put("apiKey", creds.apiKey.trim())
            target.put("baseUrl", DEFAULT_API_BASE_URL)
            target.put("wireProtocol", "openai")
            target.put("enabled", true)
            if ((target.optJSONArray("models")?.length() ?: 0) == 0) {
                target.put("models", defaultModels)
            }
            target.put("openCodeEmail", identityKey)
            if (resolvedUserId.isNotEmpty()) target.put("openCodeUserId", resolvedUserId)
            if (resolvedUserName.isNotEmpty()) target.put("openCodeUserName", resolvedUserName)
            if (resolvedKeyName.isNotEmpty()) target.put("openCodeKeyName", resolvedKeyName)
            target.put("openCodeAuthenticatedAt", authAt)
            for (i in 0 until profiles.length()) {
                profiles.optJSONObject(i)?.put("priority", i)
            }
            cfg.put("activeProfileId", target.optString("id", ""))
            cfg.put("activeProvider", "opencode")
            if (enableByok) cfg.put("enabled", true)
            cfg
        }
    }

    /** Persists an OpenCode config mutation and refreshes the running core cleanly. */
    @JvmStatic
    fun applyOpenCodeConfigChange(context: Context?): Boolean {
        if (context == null) return false
        val app = context.applicationContext ?: context
        return try {
            val hasOAuth = try {
                OAuthTokenStore.hasToken(app)
            } catch (_: Throwable) {
                false
            }
            if (AiModelManager.isHybridModeActive(app) && CoreRuntimeState.serverUrl != null) {
                if (CloudCodeHybridProxy.applyHybridTransitionOrNeedsRestart(app)) {
                    CoreServerService.restartCore(app)
                }
            } else if (AiModelManager.shouldLiveRefreshPureByokSave(
                    hasOAuth,
                    false,
                    CoreRuntimeState.serverUrl != null,
                    CoreRuntimeState.restarting,
                    AiModelManager.isCoreRunningInGatewayMode(),
                    AiModelManager.getCoreGatewayWireProtocol(),
                    AiModelManager.getConfig(app),
                )
            ) {
                CloudCodeHybridProxy.invalidateGatewayModelCacheAsync(app)
            } else {
                CoreServerService.restartCore(app)
            }
            true
        } catch (_: Throwable) {
            false
        }
    }

    private fun findProfileById(profiles: JSONArray, id: String): JSONObject? {
        for (i in 0 until profiles.length()) {
            val p = profiles.optJSONObject(i) ?: continue
            if (p.optString("id", "") == id) return p
        }
        return null
    }

    @JvmStatic
    fun switchToAccount(context: Context?, accountId: String?, enableByok: Boolean = true): Boolean {
        if (context == null || accountId.isNullOrBlank()) return false
        val id = accountId.trim()
        return AiModelManager.updateConfigLocked(context) { cfg ->
            val profiles = cfg.optJSONArray("profiles") ?: return@updateConfigLocked cfg
            val target = findProfileById(profiles, id)
            if (target == null ||
                !"opencode".equals(target.optString("providerId", ""), ignoreCase = true) ||
                target.optString("apiKey", "").trim().isEmpty()
            ) {
                return@updateConfigLocked cfg
            }
            target.put("enabled", true)
            cfg.put("activeProfileId", id)
            cfg.put("activeProvider", "opencode")
            if (enableByok) cfg.put("enabled", true)
            cfg
        }
    }

    @JvmStatic
    fun removeAccount(context: Context?, accountId: String?): Boolean {
        if (context == null || accountId.isNullOrBlank()) return false
        val id = accountId.trim()
        return AiModelManager.updateConfigLocked(context) { cfg ->
            val profiles = cfg.optJSONArray("profiles") ?: return@updateConfigLocked cfg
            val kept = JSONArray()
            var removedActive = false
            val activeId = cfg.optString("activeProfileId", "")
            for (i in 0 until profiles.length()) {
                val p = profiles.optJSONObject(i) ?: continue
                val pId = p.optString("id", "")
                val isOpenCode = "opencode".equals(p.optString("providerId", ""), ignoreCase = true)
                if (isOpenCode && pId == id) {
                    if (pId == activeId) removedActive = true
                    continue
                }
                kept.put(p)
            }
            for (i in 0 until kept.length()) {
                kept.optJSONObject(i)?.put("priority", i)
            }
            cfg.put("profiles", kept)
            if (removedActive) {
                val replacement = kept.optJSONObject(0)?.optString("id", "").orEmpty()
                cfg.put("activeProfileId", replacement)
            }
            cfg
        }
    }

    /** Disconnects OpenCode accounts (all, or a single account when accountId is provided). */
    @JvmStatic
    fun disconnect(context: Context, accountId: String? = null): Boolean {
        val targetId = accountId?.trim().orEmpty()
        if (targetId.isNotEmpty()) {
            return removeAccount(context, targetId)
        }
        return AiModelManager.updateConfigLocked(context) { cfg ->
            val profiles = cfg.optJSONArray("profiles") ?: return@updateConfigLocked cfg
            val kept = JSONArray()
            var removedActive = false
            val activeId = cfg.optString("activeProfileId", "")
            for (i in 0 until profiles.length()) {
                val p = profiles.optJSONObject(i) ?: continue
                if ("opencode".equals(p.optString("providerId", ""), ignoreCase = true)) {
                    if (p.optString("id", "") == activeId) removedActive = true
                    continue
                }
                kept.put(p)
            }
            cfg.put("profiles", kept)
            if (removedActive) {
                cfg.put("activeProfileId", kept.optJSONObject(0)?.optString("id", "").orEmpty())
            }
            cfg
        }
    }

    @JvmStatic
    fun validateApiKey(
        apiKey: String,
        modelsUrl: String = DEFAULT_MODELS_URL,
    ): ValidationResult {
        val key = apiKey.trim()
        if (key.isEmpty()) return ValidationResult(ok = false, error = "API key cannot be empty")
        val target = AiProfileStore.trimTrailingSlashes(modelsUrl.ifBlank { DEFAULT_MODELS_URL })
        var opened: HttpURLConnection? = null
        return try {
            val url = URL(target)
            if (!url.userInfo.isNullOrEmpty()) return ValidationResult(ok = false, error = "Invalid endpoint URL")
            val isHttps = url.protocol.equals("https", ignoreCase = true)
            val isLoopback = isLoopbackHttpUrl(url)
            opened = if (isHttps) {
                (url.openConnection() as? HttpsURLConnection) ?: return ValidationResult(ok = false, error = "HTTPS connection required")
            } else if (isLoopback) {
                (url.openConnection() as? HttpURLConnection) ?: return ValidationResult(ok = false, error = "HTTP connection unavailable")
            } else {
                return ValidationResult(ok = false, error = "HTTPS connection required")
            }
            opened.requestMethod = "GET"
            opened.instanceFollowRedirects = false
            opened.connectTimeout = 8000
            opened.readTimeout = 10000
            opened.setRequestProperty("Accept", "application/json")
            opened.setRequestProperty("Authorization", "Bearer $key")
            opened.setRequestProperty("User-Agent", AiModelManager.OPENCODE_CLI_USER_AGENT)
            opened.setRequestProperty("x-opencode-client", AiModelManager.OPENCODE_CLIENT_NAME)
            opened.setRequestProperty("x-opencode-session", openCodeSessionId())

            val status = opened.responseCode
            val stream = if (status in 200..299) opened.inputStream else opened.errorStream
            val body = readBoundedUtf8(stream)
            if (status == 401 || status == 403) {
                return ValidationResult(ok = false, error = "OpenCode API key rejected (HTTP $status)")
            }
            if (status !in 200..299) {
                val preview = if (body.length > 140) body.take(140) + "..." else body
                return ValidationResult(ok = false, error = "OpenCode validation failed (HTTP $status): $preview")
            }
            val email = opened.getHeaderField("X-OpenCode-Email")?.trim().orEmpty()
            ValidationResult(ok = true, email = email)
        } catch (e: Exception) {
            ValidationResult(ok = false, error = e.message ?: "Network error")
        } finally {
            try { opened?.disconnect() } catch (_: Throwable) {}
        }
    }

    private fun isLoopbackHttpUrl(url: URL): Boolean {
        if (!url.userInfo.isNullOrEmpty()) return false
        if (!url.protocol.equals("http", ignoreCase = true)) return false
        val host = url.host?.lowercase(Locale.US)?.trim('[', ']') ?: return false
        return host == "127.0.0.1" || host == "localhost" || host == "::1"
    }

    private fun readBoundedUtf8(stream: InputStream?): String {
        if (stream == null) return ""
        return stream.use { input ->
            val buf = ByteArray(8192)
            val out = ByteArrayOutputStream()
            var total = 0
            while (true) {
                val n = input.read(buf, 0, minOf(buf.size, MAX_AUTH_RESPONSE_BYTES - total))
                if (n <= 0) break
                out.write(buf, 0, n)
                total += n
                if (total >= MAX_AUTH_RESPONSE_BYTES) break
            }
            String(out.toByteArray(), StandardCharsets.UTF_8)
        }
    }

    @JvmStatic
    fun addApiKeyAccount(
        context: Context,
        apiKey: String,
        label: String? = null,
        validateOnline: Boolean = true,
    ): Pair<Credentials?, String?> {
        val key = apiKey.trim()
        if (key.isEmpty()) return Pair(null, "OpenCode API key cannot be empty.")
        var email = ""
        var authAt = nowIsoUtc()
        if (validateOnline) {
            val res = validateApiKey(key)
            if (!res.ok) return Pair(null, res.error)
            email = res.email
            authAt = nowIsoUtc()
        }
        val creds = Credentials(
            apiKey = key,
            email = email,
            authenticatedAt = authAt,
        )
        saveCredentialsAsProfile(
            context = context,
            creds = creds,
            enableByok = true,
            emailOverride = email,
            displayNameOverride = label?.trim()?.ifEmpty { null },
        )
        return Pair(creds, null)
    }

    @JvmStatic
    fun importFromLocalAuthFile(
        context: Context,
        validateOnline: Boolean = true,
    ): Pair<Credentials?, String?> {
        val creds = readLocalAuthFile(context)
            ?: return Pair(null, "No ~/.local/share/opencode/auth.json found. Add an API key or open Console.")
        if (validateOnline) {
            val res = validateApiKey(creds.apiKey)
            if (!res.ok) {
                return Pair(null, res.error)
            }
            val enriched = creds.copy(
                email = creds.email.ifBlank { res.email },
                authenticatedAt = creds.authenticatedAt.ifBlank { nowIsoUtc() },
            )
            saveCredentialsAsProfile(
                context = context,
                creds = enriched,
                enableByok = true,
                emailOverride = enriched.email,
                userIdOverride = enriched.userId,
                keyNameOverride = enriched.keyName,
            )
            return Pair(enriched, null)
        }
        saveCredentialsAsProfile(context, creds, enableByok = true)
        return Pair(creds, null)
    }

    /**
     * Opens the OpenCode Console in the user's browser so they can sign in and
     * create/copy an `OPENCODE_API_KEY`.
     */
    @JvmStatic
    fun openConsoleLogin(
        activity: Activity,
        onOpened: (Boolean) -> Unit = {},
    ) {
        val opened = try {
            CustomTabLauncher().openInBrowser(activity, DEFAULT_CONSOLE_URL)
        } catch (_: Throwable) {
            false
        }
        onOpened(opened)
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
        // Paid Console / Go models.
        add("claude-sonnet-4-6", "Claude Sonnet 4.6 (OpenCode)", true, 200000, 64000)
        add("gpt-5.2", "GPT-5.2 (OpenCode)", true, 400000, 32768)
        add("gemini-3.5-flash", "Gemini 3.5 Flash (OpenCode)", true, 1048576, 65536)
        add("glm-5.3", "GLM-5.3 (OpenCode)", true, 200000, 32768)
        return arr
    }


    private fun openCodeSessionId(): String {
        val now = System.currentTimeMillis()
        val value = now.inv()
        val timeHex = StringBuilder(12)
        for (i in 0 until 6) {
            val b = ((value ushr (40 - 8 * i)) and 0xff).toInt()
            timeHex.append(String.format(Locale.US, "%02x", b))
        }
        val alphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
        val rnd = java.security.SecureRandom()
        val sb = StringBuilder(40)
        sb.append("ses_").append(timeHex)
        repeat(14) { sb.append(alphabet[rnd.nextInt(alphabet.length)]) }
        return sb.toString()
    }
}

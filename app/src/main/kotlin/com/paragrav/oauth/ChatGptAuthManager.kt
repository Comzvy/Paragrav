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
import java.util.UUID
import java.util.concurrent.atomic.AtomicBoolean
import javax.net.ssl.HttpsURLConnection

/**
 * Manages official, safe ChatGPT authentication for Paragrav:
 * 1. "Sign in with ChatGPT" OAuth 2.0 + PKCE (S256) via `https://auth.openai.com`
 *    using dynamic_agent_client registration and scope `chatgpt.tokens.use.direct`
 * 2. Official OpenAI API Key (`sk-...`) validated via `GET https://api.openai.com/v1/models`
 *
 * Refresh tokens honor `earliest_refresh_at` from OpenAI token responses.
 * Secrets are never exposed in status JSON or UI payloads.
 */
object ChatGptAuthManager {

    private const val TAG = "ChatGptAuth"
    const val DEFAULT_API_BASE_URL = "https://api.openai.com/v1"
    const val DEFAULT_MODELS_URL = "https://api.openai.com/v1/models"
    const val DEFAULT_CONSOLE_URL = "https://platform.openai.com/api-keys"
    const val DEFAULT_OAUTH_ISSUER = "https://auth.openai.com"
    const val DEFAULT_AUTHORIZE_URL = "https://auth.openai.com/api/accounts/authorize"
    const val DEFAULT_TOKEN_URL = "https://auth.openai.com/api/accounts/oauth/token"
    const val DYNAMIC_CLIENT_ID = "dynamic_agent_client"
    const val AGENT_NAME_HINT = "Paragrav"
    const val DEFAULT_OAUTH_SCOPES = "openid profile email offline_access resource.invoke chatgpt.tokens.use.direct"
    const val OAUTH_RESOURCE = "https://api.openai.com/v1"

    private const val AUTH_TIMEOUT_MS = 12_000
    private const val LOGIN_TIMEOUT_MS = 3 * 60 * 1000L
    private const val REFRESH_SKEW_MS = 60_000L
    private const val MAX_AUTH_RESPONSE_BYTES = 1024 * 1024

    data class Credentials(
        val authMode: String = "oauth",
        val apiKey: String,
        val refreshToken: String = "",
        val tokenExpiresAt: String = "",
        val earliestRefreshAt: Long = 0L,
        val oauthClientId: String = "",
        val email: String = "",
        val userId: String = "",
        val userName: String = "",
        val planType: String = "",
        val keyName: String = "",
        val authenticatedAt: String = "",
    )

    data class Account(
        val id: String,
        val name: String,
        val authMode: String = "oauth",
        val email: String = "",
        val userId: String = "",
        val userName: String = "",
        val planType: String = "",
        val keyName: String = "",
        val authenticatedAt: String = "",
        val tokenExpiresAt: String = "",
        val earliestRefreshAt: Long = 0L,
        val hasRefreshToken: Boolean = false,
        val clientId: String = "",
        val active: Boolean = false,
        val enabled: Boolean = true,
        val priority: Int = 0,
    )

    @Volatile private var activeServer: ServerSocket? = null
    @Volatile private var activeCancelled = AtomicBoolean(false)
    @Volatile private var browserLoginInProgress = AtomicBoolean(false)

    @JvmStatic
    fun validateCallbackPort(raw: String?): Pair<Int?, String?> {
        val trimmed = raw?.trim().orEmpty()
        if (trimmed.isEmpty() || trimmed == "0") return Pair(0, null)
        if (!trimmed.all { it in '0'..'9' }) {
            return Pair(null, "Invalid OAuth callback port \"$trimmed\": expected 0 or 1024..65535.")
        }
        val port = trimmed.toIntOrNull()
        if (port == null || port < 0 || port > 65535) {
            return Pair(null, "Invalid OAuth callback port \"$trimmed\": expected 0 or 1024..65535.")
        }
        if (port < 1024) {
            return Pair(null, "Invalid OAuth callback port $port: port must be 0 (ephemeral) or in 1024..65535.")
        }
        if (port in 45257..45274) {
            return Pair(null, "OAuth callback port $port is reserved by Paragrav; choose another port.")
        }
        return Pair(port, null)
    }

    private fun base64UrlNoPad(bytes: ByteArray): String {
        val alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"
        val sb = StringBuilder((bytes.size * 4 + 2) / 3)
        var i = 0
        while (i < bytes.size) {
            val b0 = bytes[i].toInt() and 0xff
            val b1 = if (i + 1 < bytes.size) bytes[i + 1].toInt() and 0xff else 0
            val b2 = if (i + 2 < bytes.size) bytes[i + 2].toInt() and 0xff else 0
            sb.append(alphabet[b0 ushr 2])
            sb.append(alphabet[((b0 and 0x03) shl 4) or (b1 ushr 4)])
            if (i + 1 < bytes.size) sb.append(alphabet[((b1 and 0x0f) shl 2) or (b2 ushr 6)])
            if (i + 2 < bytes.size) sb.append(alphabet[b2 and 0x3f])
            i += 3
        }
        return sb.toString()
    }

    internal fun generatePkcePair(): Pair<String, String> {
        val bytes = ByteArray(32)
        SecureRandom().nextBytes(bytes)
        val verifier = base64UrlNoPad(bytes)
        val digest = MessageDigest.getInstance("SHA-256").digest(verifier.toByteArray(StandardCharsets.UTF_8))
        val challenge = base64UrlNoPad(digest)
        return Pair(verifier, challenge)
    }

    private fun redact(text: String, vararg secrets: String): String {
        var out = text
        for (s in secrets) {
            if (s.isNotBlank() && s.length >= 4) {
                out = out.replace(s, "[REDACTED]")
            }
        }
        return out
    }

    private fun JSONObject.optClean(key: String): String {
        if (!has(key) || isNull(key)) return ""
        val v = optString(key, "").trim()
        return if (v.equals("null", ignoreCase = true)) "" else v
    }

    @JvmStatic
    fun ensureExtAgentHostId(context: Context?): String {
        val baseDir = context?.applicationContext?.filesDir ?: context?.filesDir ?: File(System.getProperty("java.io.tmpdir") ?: ".")
        val cfgDir = File(baseDir, "config")
        if (!cfgDir.exists()) cfgDir.mkdirs()
        val f = File(cfgDir, "chatgpt-host-id")
        try {
            if (f.isFile) {
                val existing = f.readText(StandardCharsets.UTF_8).trim()
                if (existing.startsWith("urn:uuid:") && existing.length >= 20) return existing
            }
        } catch (_: Exception) {
        }
        val generated = "urn:uuid:" + UUID.randomUUID().toString()
        try {
            f.writeText("$generated\n", StandardCharsets.UTF_8)
            f.setReadable(false, false)
            f.setReadable(true, true)
            f.setWritable(false, false)
            f.setWritable(true, true)
        } catch (e: Exception) {
            Log.w(TAG, "Failed to persist ChatGPT host id: ${e.message}")
        }
        return generated
    }

    @JvmStatic
    internal fun decodeJwtClaimsUnverified(idToken: String?): JSONObject? {
        val token = idToken?.trim().orEmpty()
        if (token.isEmpty()) return null
        val parts = token.split(".")
        if (parts.size < 2) return null
        return try {
            val payload = android.util.Base64.decode(parts[1], android.util.Base64.URL_SAFE or android.util.Base64.NO_WRAP or android.util.Base64.NO_PADDING)
            JSONObject(String(payload, StandardCharsets.UTF_8))
        } catch (_: Exception) {
            null
        }
    }

    @JvmStatic
    internal fun buildAuthorizeUrl(
        clientId: String,
        extHostId: String,
        redirectUri: String,
        state: String,
        challenge: String,
    ): String {
        val isDynamic = clientId.isBlank() || clientId == DYNAMIC_CLIENT_ID
        val q = StringBuilder()
        fun add(k: String, v: String) {
            if (q.isNotEmpty()) q.append('&')
            q.append(URLEncoder.encode(k, "UTF-8")).append('=').append(URLEncoder.encode(v, "UTF-8"))
        }
        add("response_type", "code")
        add("client_id", if (isDynamic) DYNAMIC_CLIENT_ID else clientId)
        add("redirect_uri", redirectUri)
        add("scope", DEFAULT_OAUTH_SCOPES)
        add("resource", OAUTH_RESOURCE)
        add("state", state)
        add("code_challenge", challenge)
        add("code_challenge_method", "S256")
        if (isDynamic) add("agent_name_hint", AGENT_NAME_HINT)
        if (extHostId.isNotEmpty()) add("ext_agent_host_id", extHostId)
        return "$DEFAULT_AUTHORIZE_URL?$q"
    }

    private fun parseEarliestRefresh(raw: Any?): Long {
        return when (raw) {
            is Number -> raw.toLong()
            is String -> raw.trim().toLongOrNull() ?: 0L
            else -> 0L
        }
    }

    private fun parseExpiresAt(raw: Any?): String {
        if (raw is Number && raw.toLong() > 0L) {
            return isoFromEpochSeconds(raw.toLong())
        }
        val s = raw?.toString()?.trim().orEmpty()
        if (s.toLongOrNull()?.let { it > 0L } == true) {
            return isoFromEpochSeconds(s.toLong())
        }
        return s
    }

    private fun isoFromEpochSeconds(sec: Long): String {
        val fmt = SimpleDateFormat("yyyy-MM-dd'T'HH:mm:ss'Z'", Locale.US)
        fmt.timeZone = TimeZone.getTimeZone("UTC")
        return fmt.format(Date(sec * 1000L))
    }

    private fun httpsGet(urlStr: String, bearerToken: String): Pair<Int, String> {
        return try {
            val conn = URL(urlStr).openConnection() as HttpsURLConnection
            conn.requestMethod = "GET"
            conn.instanceFollowRedirects = false
            conn.connectTimeout = AUTH_TIMEOUT_MS
            conn.readTimeout = AUTH_TIMEOUT_MS
            conn.setRequestProperty("Accept", "application/json")
            if (bearerToken.isNotEmpty()) {
                conn.setRequestProperty("Authorization", "Bearer $bearerToken")
            }
            val status = conn.responseCode
            val stream: InputStream? = if (status in 200..299) conn.inputStream else conn.errorStream
            val text = readLimited(stream, MAX_AUTH_RESPONSE_BYTES)
            conn.disconnect()
            Pair(status, text)
        } catch (e: Exception) {
            Pair(-1, e.message ?: e.toString())
        }
    }

    private fun httpsPostForm(urlStr: String, form: Map<String, String>): Pair<Int, String> {
        return try {
            val encoded = form.entries.joinToString("&") {
                URLEncoder.encode(it.key, "UTF-8") + "=" + URLEncoder.encode(it.value, "UTF-8")
            }.toByteArray(StandardCharsets.UTF_8)
            val conn = URL(urlStr).openConnection() as HttpsURLConnection
            conn.requestMethod = "POST"
            conn.instanceFollowRedirects = false
            conn.connectTimeout = AUTH_TIMEOUT_MS
            conn.readTimeout = AUTH_TIMEOUT_MS
            conn.doOutput = true
            conn.setFixedLengthStreamingMode(encoded.size)
            conn.setRequestProperty("Content-Type", "application/x-www-form-urlencoded")
            conn.setRequestProperty("Accept", "application/json")
            conn.outputStream.use { it.write(encoded); it.flush() }
            val status = conn.responseCode
            val stream: InputStream? = if (status in 200..299) conn.inputStream else conn.errorStream
            val text = readLimited(stream, MAX_AUTH_RESPONSE_BYTES)
            conn.disconnect()
            Pair(status, text)
        } catch (e: Exception) {
            Pair(-1, e.message ?: e.toString())
        }
    }

    private fun readLimited(stream: InputStream?, maxBytes: Int): String {
        if (stream == null) return ""
        return try {
            stream.use { inp ->
                val out = ByteArrayOutputStream()
                val buf = ByteArray(8192)
                var total = 0
                while (true) {
                    val n = inp.read(buf)
                    if (n <= 0) break
                    total += n
                    if (total > maxBytes) break
                    out.write(buf, 0, n)
                }
                out.toString(StandardCharsets.UTF_8.name())
            }
        } catch (_: Exception) {
            ""
        }
    }

    internal fun parseModelsJson(body: String): JSONArray {
        val out = JSONArray()
        val parsed = try { JSONObject(body) } catch (_: Exception) { return out }
        val dataArr = parsed.optJSONArray("data") ?: return out
        val seen = HashSet<String>()
        for (i in 0 until dataArr.length()) {
            val m = dataArr.optJSONObject(i) ?: continue
            if (m.has("visibility") && !m.isNull("visibility")) {
                val vis = m.optString("visibility", "").trim()
                if (vis.isNotEmpty() && vis != "list") continue
            }
            val id = m.optString("id", "").trim()
            if (id.isEmpty() || !seen.add(id)) continue
            val lower = id.lowercase(Locale.US)
            if (lower.contains("embedding") || lower.contains("whisper") ||
                lower.contains("tts-") || lower.contains("dall-e") ||
                lower.contains("moderation") || lower.contains("transcribe")
            ) continue
            val disp = m.optString("display_name", m.optString("displayName", id)).ifBlank { id }
            val thinking = AiProfileStore.isReasoningModelId(id)
            val item = JSONObject()
                .put("modelId", id)
                .put("displayName", disp)
                .put("supportsThinking", thinking)
                .put("enabled", true)
                .put("maxTokens", m.optLong("context_window", m.optLong("max_tokens", 128000L)))
                .put("maxOutputTokens", m.optLong("max_output_tokens", 32768L))
            if (thinking) {
                item.put("supportedEfforts", JSONArray().put("low").put("medium").put("high"))
                item.put("defaultEffort", "medium")
            }
            out.put(item)
        }
        return out
    }

    internal fun validateAccessToken(
        token: String,
        modelsUrl: String = DEFAULT_MODELS_URL,
    ): Pair<JSONArray?, String?> {
        val key = token.trim()
        if (key.isEmpty()) return Pair(null, "ChatGPT token or API key cannot be empty.")
        if (!modelsUrl.startsWith("https://")) return Pair(null, "ChatGPT validation requires https://.")
        val (status, body) = httpsGet(modelsUrl, key)
        if (status == -1) return Pair(null, redact("ChatGPT validation request failed: $body", key))
        if (status == 401 || status == 403) return Pair(null, "ChatGPT/OpenAI credentials rejected (HTTP $status).")
        if (status !in 200..299) {
            return Pair(null, "ChatGPT/OpenAI validation failed (HTTP $status): ${redact(body.take(160), key)}")
        }
        val models = parseModelsJson(body)
        return if (models.length() > 0) Pair(models, null) else Pair(null, "Empty model catalog returned.")
    }

    @JvmStatic
    internal fun getSavedAccountsFromConfig(cfg: JSONObject): List<Account> {
        val activeId = cfg.optString("activeProfileId", "")
        val activeProvider = cfg.optString("activeProvider", "")
        val hybridActive = !"chatgpt".equals(activeProvider, ignoreCase = true) || activeId.isEmpty()
        val out = ArrayList<Account>()
        for (spec in AiProfileStore.extractSpecs(cfg)) {
            if (!"chatgpt".equals(spec.providerId, ignoreCase = true) || spec.apiKey.isEmpty()) continue
            val raw = spec.rawJson ?: JSONObject()
            val authMode = raw.optClean("chatgptAuthMode").ifBlank { "oauth" }.lowercase(Locale.US)
            out.add(
                Account(
                    id = spec.id,
                    name = spec.name.ifBlank { "ChatGPT Account" },
                    authMode = authMode,
                    email = raw.optClean("chatgptEmail").ifBlank { raw.optClean("email") },
                    userId = raw.optClean("chatgptUserId").ifBlank { raw.optClean("userId") },
                    userName = raw.optClean("chatgptUserName"),
                    planType = raw.optClean("chatgptPlanType"),
                    keyName = raw.optClean("chatgptKeyName"),
                    authenticatedAt = raw.optClean("chatgptAuthenticatedAt"),
                    tokenExpiresAt = raw.optClean("chatgptTokenExpiresAt"),
                    earliestRefreshAt = raw.optClean("chatgptEarliestRefreshAt").toLongOrNull() ?: 0L,
                    hasRefreshToken = raw.optClean("chatgptRefreshToken").isNotEmpty(),
                    clientId = raw.optClean("chatgptOAuthClientId"),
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
    fun getSavedAccounts(context: Context?): List<Account> {
        if (context == null) return emptyList()
        return getSavedAccountsFromConfig(AiModelManager.getConfig(context))
    }

    @JvmStatic
    internal fun buildAccountsStatusJsonFromConfig(cfg: JSONObject): String {
        val root = JSONObject()
        try {
            val accounts = getSavedAccountsFromConfig(cfg)
            val active = accounts.firstOrNull { it.active }
            root.put("ok", true)
            root.put("activeAccountId", active?.id ?: "")
            root.put("activeAccountName", active?.name ?: "")
            root.put("connected", active != null)
            root.put("signedIn", active != null)
            root.put("loginInProgress", browserLoginInProgress.get())
            val arr = JSONArray()
            for (a in accounts) {
                arr.put(
                    JSONObject()
                        .put("id", a.id)
                        .put("name", a.name)
                        .put("authMode", a.authMode)
                        .put("email", a.email)
                        .put("userId", a.userId)
                        .put("userName", a.userName)
                        .put("planType", a.planType)
                        .put("keyName", a.keyName)
                        .put("authenticatedAt", a.authenticatedAt)
                        .put("tokenExpiresAt", a.tokenExpiresAt)
                        .put("earliestRefreshAt", a.earliestRefreshAt)
                        .put("hasRefreshToken", a.hasRefreshToken)
                        .put("clientId", a.clientId)
                        .put("active", a.active)
                        .put("enabled", a.enabled)
                        .put("priority", a.priority),
                )
            }
            root.put("accounts", arr)
        } catch (e: Exception) {
            root.put("ok", false)
            root.put("error", e.message ?: "Failed to load ChatGPT accounts")
        }
        return root.toString()
    }

    @JvmStatic
    fun getAccountsStatusJson(context: Context?): String {
        val cfg = if (context != null) AiModelManager.getConfig(context) else JSONObject()
        return buildAccountsStatusJsonFromConfig(cfg)
    }

    private fun defaultModelsArray(): JSONArray {
        return JSONArray()
            .put(JSONObject().put("modelId", "gpt-5.2").put("displayName", "GPT-5.2").put("supportsThinking", true).put("enabled", true).put("maxTokens", 400000L).put("maxOutputTokens", 32768L).put("supportedEfforts", JSONArray().put("low").put("medium").put("high").put("xhigh")).put("defaultEffort", "medium"))
            .put(JSONObject().put("modelId", "gpt-5").put("displayName", "GPT-5").put("supportsThinking", true).put("enabled", true).put("maxTokens", 400000L).put("maxOutputTokens", 32768L).put("supportedEfforts", JSONArray().put("low").put("medium").put("high")).put("defaultEffort", "medium"))
            .put(JSONObject().put("modelId", "gpt-4.1").put("displayName", "GPT-4.1").put("supportsThinking", false).put("enabled", true).put("maxTokens", 1047576L).put("maxOutputTokens", 32768L))
            .put(JSONObject().put("modelId", "gpt-4.1-mini").put("displayName", "GPT-4.1 Mini").put("supportsThinking", false).put("enabled", true).put("maxTokens", 1047576L).put("maxOutputTokens", 32768L))
            .put(JSONObject().put("modelId", "o4-mini").put("displayName", "OpenAI o4-mini (Reasoning)").put("supportsThinking", true).put("enabled", true).put("maxTokens", 200000L).put("maxOutputTokens", 100000L).put("supportedEfforts", JSONArray().put("low").put("medium").put("high")).put("defaultEffort", "medium"))
            .put(JSONObject().put("modelId", "o3").put("displayName", "OpenAI o3 (Reasoning)").put("supportsThinking", true).put("enabled", true).put("maxTokens", 200000L).put("maxOutputTokens", 100000L).put("supportedEfforts", JSONArray().put("low").put("medium").put("high")).put("defaultEffort", "medium"))
    }

    private fun ensureChatGptModels(cfg: JSONObject): JSONArray {
        val providers = cfg.optJSONObject("providers") ?: JSONObject().also { cfg.put("providers", it) }
        val prov = providers.optJSONObject("chatgpt") ?: JSONObject().apply {
            put("name", "ChatGPT Account")
            put("description", "Sign in with ChatGPT (OAuth 2.0 + PKCE) or OpenAI API Key")
            put("apiKey", "")
            put("baseUrl", DEFAULT_API_BASE_URL)
            put("wireProtocol", "openai_responses")
            put("customHeaders", JSONObject())
            put("models", defaultModelsArray())
            providers.put("chatgpt", this)
        }
        val existing = prov.optJSONArray("models")
        if (existing != null && existing.length() > 0) return existing
        val defs = defaultModelsArray()
        prov.put("models", defs)
        return defs
    }

    private fun normalizeIdentity(rawEmail: String?, userName: String?, userId: String?, apiKey: String): String {
        val email = rawEmail?.trim().orEmpty()
        if (email.isNotEmpty()) return email
        val name = userName?.trim().orEmpty()
        if (name.contains("@")) return name
        val snapshot = if (apiKey.isNotBlank()) {
            MessageDigest.getInstance("SHA-256")
                .digest(apiKey.trim().toByteArray(StandardCharsets.UTF_8))
                .take(6).joinToString("") { String.format(Locale.US, "%02x", it) }
        } else {
            userId?.trim().orEmpty().ifEmpty { UUID.randomUUID().toString().take(8) }
        }
        return "chatgpt-$snapshot"
    }

    @JvmStatic
    internal fun saveAccountInConfig(
        cfg: JSONObject,
        creds: Credentials,
        label: String?,
        discoveredModels: JSONArray?,
    ): String {
        val modelsArr = if (discoveredModels != null && discoveredModels.length() > 0) discoveredModels else ensureChatGptModels(cfg)
        val cleanLabel = label?.trim().orEmpty()
        val email = creds.email.trim()
        val userName = creds.userName.trim()
        val userId = creds.userId.trim()
        val identity = normalizeIdentity(email, userName, userId, creds.apiKey)
        val profiles = cfg.optJSONArray("profiles") ?: JSONArray().also { cfg.put("profiles", it) }
        val providerProfiles = ArrayList<JSONObject>()
        var target: JSONObject? = null
        for (i in 0 until profiles.length()) {
            val p = profiles.optJSONObject(i) ?: continue
            if (!"chatgpt".equals(p.optString("providerId", ""), ignoreCase = true)) continue
            providerProfiles.add(p)
            if (target == null) {
                val matchEmail = email.isNotEmpty() && p.optString("chatgptEmail", "").equals(email, ignoreCase = true)
                val matchUser = userId.isNotEmpty() && p.optString("chatgptUserId", "").equals(userId, ignoreCase = true)
                val matchKey = p.optString("apiKey", "").trim() == creds.apiKey.trim()
                if (matchEmail || matchUser || matchKey) target = p
            }
        }
        if (target == null) {
            val idx = providerProfiles.size + 1
            val hash = MessageDigest.getInstance("SHA-256")
                .digest((identity + ":" + creds.authMode + ":" + creds.refreshToken + ":" + creds.keyName).toByteArray(StandardCharsets.UTF_8))
                .take(5).joinToString("") { String.format(Locale.US, "%02x", it) }
            target = JSONObject()
                .put("id", "prof_chatgpt_$hash")
                .put("name", if (cleanLabel.isNotEmpty()) cleanLabel else if (email.isNotEmpty()) "ChatGPT ($email)" else "ChatGPT Account")
                .put("providerId", "chatgpt")
                .put("apiKey", creds.apiKey)
                .put("baseUrl", DEFAULT_API_BASE_URL)
                .put("wireProtocol", if (creds.authMode == "api_key") "openai" else "openai_responses")
                .put("enabled", true)
                .put("priority", providerProfiles.size)
                .put("models", modelsArr)
            profiles.put(target)
        } else {
            if (cleanLabel.isNotEmpty()) target.put("name", cleanLabel)
            target.put("apiKey", creds.apiKey)
            target.put("baseUrl", DEFAULT_API_BASE_URL)
            target.put("wireProtocol", if (creds.authMode == "api_key") "openai" else "openai_responses")
            target.put("enabled", true)
            target.put("models", modelsArr)
        }
        target.put("chatgptAuthMode", creds.authMode)
        if (creds.refreshToken.isNotEmpty()) target.put("chatgptRefreshToken", creds.refreshToken)
        if (creds.tokenExpiresAt.isNotEmpty()) target.put("chatgptTokenExpiresAt", creds.tokenExpiresAt)
        if (creds.earliestRefreshAt > 0L) target.put("chatgptEarliestRefreshAt", creds.earliestRefreshAt.toString())
        if (creds.oauthClientId.isNotEmpty()) target.put("chatgptOAuthClientId", creds.oauthClientId)
        if (email.isNotEmpty()) target.put("chatgptEmail", email)
        if (userId.isNotEmpty()) target.put("chatgptUserId", userId)
        if (userName.isNotEmpty()) target.put("chatgptUserName", userName)
        if (creds.planType.isNotEmpty()) target.put("chatgptPlanType", creds.planType)
        if (creds.keyName.isNotEmpty()) target.put("chatgptKeyName", creds.keyName)
        if (creds.authenticatedAt.isNotEmpty()) target.put("chatgptAuthenticatedAt", creds.authenticatedAt)

        var nextPrio = 0
        for (i in 0 until profiles.length()) {
            val p = profiles.optJSONObject(i) ?: continue
            if ("chatgpt".equals(p.optString("providerId", ""), ignoreCase = true)) {
                p.put("priority", nextPrio++)
            }
        }
        cfg.put("activeProvider", "chatgpt")
        cfg.put("activeProfileId", target.optString("id", ""))
        cfg.put("enabled", true)
        return target.optString("id", "")
    }

    @JvmStatic
    fun addApiKeyAccount(
        context: Context?,
        apiKey: String,
        label: String?,
        validateOnline: Boolean = true,
    ): Pair<Credentials?, String?> {
        if (context == null) return Pair(null, "Context unavailable.")
        val key = apiKey.trim()
        if (key.isEmpty()) return Pair(null, "OpenAI API key cannot be empty.")
        var models: JSONArray? = null
        if (validateOnline) {
            val (m, err) = validateAccessToken(key, DEFAULT_MODELS_URL)
            if (err != null) return Pair(null, err)
            models = m
        }
        val creds = Credentials(
            authMode = "api_key",
            apiKey = key,
            keyName = label?.trim().orEmpty(),
            authenticatedAt = SimpleDateFormat("yyyy-MM-dd'T'HH:mm:ss'Z'", Locale.US).apply {
                timeZone = TimeZone.getTimeZone("UTC")
            }.format(Date()),
        )
        val cfg = AiModelManager.getConfig(context)
        saveAccountInConfig(cfg, creds, label, models)
        AiModelManager.saveConfigJson(context, cfg.toString())
        return Pair(creds, null)
    }

    @JvmStatic
    fun switchToAccount(context: Context?, accountId: String?, enableByok: Boolean = true): Boolean {
        if (context == null || accountId.isNullOrBlank()) return false
        val id = accountId.trim()
        val cfg = AiModelManager.getConfig(context)
        val profiles = cfg.optJSONArray("profiles") ?: return false
        var found = false
        for (i in 0 until profiles.length()) {
            val p = profiles.optJSONObject(i) ?: continue
            if ("chatgpt".equals(p.optString("providerId", ""), ignoreCase = true) && p.optString("id", "") == id) {
                p.put("enabled", true)
                found = true
                break
            }
        }
        if (!found) return false
        cfg.put("activeProvider", "chatgpt")
        cfg.put("activeProfileId", id)
        if (enableByok) cfg.put("enabled", true)
        AiModelManager.saveConfigJson(context, cfg.toString())
        return true
    }

    @JvmStatic
    fun removeAccount(context: Context?, accountId: String?): Boolean {
        if (context == null || accountId.isNullOrBlank()) return false
        val id = accountId.trim()
        val cfg = AiModelManager.getConfig(context)
        val profiles = cfg.optJSONArray("profiles") ?: return false
        val kept = JSONArray()
        var removed = false
        for (i in 0 until profiles.length()) {
            val p = profiles.optJSONObject(i) ?: continue
            if ("chatgpt".equals(p.optString("providerId", ""), ignoreCase = true) && p.optString("id", "") == id) {
                removed = true
                continue
            }
            kept.put(p)
        }
        if (!removed) return false
        cfg.put("profiles", kept)
        if (cfg.optString("activeProfileId", "") == id) {
            cfg.put("activeProfileId", "")
            if ("chatgpt".equals(cfg.optString("activeProvider", ""), ignoreCase = true)) {
                cfg.put("activeProvider", "gemini")
            }
        }
        AiModelManager.saveConfigJson(context, cfg.toString())
        return true
    }

    @JvmStatic
    fun applyChatGptConfigChange(context: Context?): Boolean {
        if (context == null) return false
        val app = context.applicationContext ?: context
        return try {
            val hasOAuth = try { OAuthTokenStore.hasToken(app) } catch (_: Throwable) { false }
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

    private fun needsRefresh(raw: JSONObject, accessToken: String): Boolean {
        if (!"oauth".equals(raw.optClean("chatgptAuthMode"), ignoreCase = true)) return false
        if (raw.optClean("chatgptRefreshToken").isEmpty()) return false
        val nowMs = System.currentTimeMillis()
        if (accessToken.isBlank()) return true
        val expStr = raw.optClean("chatgptTokenExpiresAt")
        val expMs = expStr.toLongOrNull()?.let { if (it < 10_000_000_000L) it * 1000L else it }
            ?: try {
                val fmt = SimpleDateFormat("yyyy-MM-dd'T'HH:mm:ss'Z'", Locale.US).apply {
                    timeZone = TimeZone.getTimeZone("UTC")
                }
                fmt.parse(expStr)?.time
            } catch (_: Exception) { null }
        if (expMs != null && nowMs >= expMs) return true
        val earliest = raw.optClean("chatgptEarliestRefreshAt").toLongOrNull() ?: 0L
        if (earliest > 0L) {
            return (nowMs / 1000L) >= earliest
        }
        if (expMs == null) return false
        return nowMs + REFRESH_SKEW_MS >= expMs
    }

    @JvmStatic
    internal fun refreshOAuthToken(refreshToken: String, clientId: String): Pair<Credentials?, String?> {
        val ref = refreshToken.trim()
        if (ref.isEmpty()) return Pair(null, "ChatGPT OAuth profile has no refresh token.")
        val cid = clientId.trim()
        if (cid.isEmpty()) return Pair(null, "ChatGPT OAuth profile has no client ID.")
        val (status, body) = httpsPostForm(
            DEFAULT_TOKEN_URL,
            mapOf(
                "grant_type" to "refresh_token",
                "client_id" to cid,
                "refresh_token" to ref,
            ),
        )
        if (status == -1) return Pair(null, redact("ChatGPT token refresh failed: $body", ref))
        if (status !in 200..299) {
            return Pair(null, "ChatGPT token refresh failed (HTTP $status): ${redact(body.take(160), ref)}")
        }
        return try {
            val obj = JSONObject(body)
            val at = obj.optString("access_token", "").trim()
            if (at.isEmpty()) return Pair(null, "ChatGPT token refresh missing access_token.")
            val newRef = obj.optString("refresh_token", "").trim().ifEmpty { ref }
            val expIn = obj.optLong("expires_in", 0L)
            val expAt = parseExpiresAt(obj.opt("expires_at")).ifEmpty {
                if (expIn > 0L) isoFromEpochSeconds(System.currentTimeMillis() / 1000L + expIn) else ""
            }
            val earliest = parseEarliestRefresh(obj.opt("earliest_refresh_at"))
            Pair(
                Credentials(
                    authMode = "oauth",
                    apiKey = at,
                    refreshToken = newRef,
                    tokenExpiresAt = expAt,
                    earliestRefreshAt = earliest,
                    oauthClientId = cid,
                ),
                null,
            )
        } catch (e: Exception) {
            Pair(null, "Invalid ChatGPT token refresh JSON: ${redact(e.message ?: "parse error", ref)}")
        }
    }

    @JvmStatic
    fun ensureFreshAccessToken(context: Context?, spec: AiProfileStore.ProfileSpec): Pair<String, String?> {
        if (spec.wireProtocol.isEmpty() && !"chatgpt".equals(spec.providerId, ignoreCase = true)) {
            return Pair(spec.apiKey, null)
        }
        val raw = spec.rawJson ?: JSONObject()
        if (!needsRefresh(raw, spec.apiKey)) return Pair(spec.apiKey, null)
        val ref = raw.optClean("chatgptRefreshToken")
        val cid = raw.optClean("chatgptOAuthClientId")
        val (refreshed, err) = refreshOAuthToken(ref, cid)
        if (err != null || refreshed == null) return Pair(spec.apiKey, err ?: "ChatGPT token refresh failed.")
        if (context != null) {
            try {
                val cfg = AiModelManager.getConfig(context)
                val profiles = cfg.optJSONArray("profiles")
                if (profiles != null) {
                    for (i in 0 until profiles.length()) {
                        val p = profiles.optJSONObject(i) ?: continue
                        if (p.optString("id", "") != spec.id) continue
                        p.put("apiKey", refreshed.apiKey)
                        if (refreshed.refreshToken.isNotEmpty()) p.put("chatgptRefreshToken", refreshed.refreshToken)
                        if (refreshed.tokenExpiresAt.isNotEmpty()) p.put("chatgptTokenExpiresAt", refreshed.tokenExpiresAt)
                        if (refreshed.earliestRefreshAt > 0L) p.put("chatgptEarliestRefreshAt", refreshed.earliestRefreshAt.toString())
                        break
                    }
                }
                AiModelManager.saveConfigJson(context, cfg.toString())
            } catch (e: Exception) {
                Log.w(TAG, "Failed to persist refreshed ChatGPT tokens: ${e.message}")
            }
        }
        return Pair(refreshed.apiKey, null)
    }

    @JvmStatic
    fun beginOAuthLogin(
        activity: Activity,
        clientId: String?,
        callbackPort: String?,
        onResult: (Credentials?, String?) -> Unit,
    ) {
        if (!browserLoginInProgress.compareAndSet(false, true)) {
            onResult(null, "ChatGPT sign-in is already in progress.")
            return
        }
        val (port, portErr) = validateCallbackPort(callbackPort)
        if (port == null || portErr != null) {
            browserLoginInProgress.set(false)
            onResult(null, portErr)
            return
        }
        activeCancelled.set(false)
        Thread({
            var server: ServerSocket? = null
            var verifier = ""
            var extHostId = ""
            try {
                val appCtx = activity.applicationContext
                extHostId = ensureExtAgentHostId(appCtx)
                val stateBytes = ByteArray(16).also { SecureRandom().nextBytes(it) }
                val state = stateBytes.joinToString("") { String.format(Locale.US, "%02x", it) }
                val pkce = generatePkcePair()
                verifier = pkce.first
                val challenge = pkce.second
                server = ServerSocket(port ?: 0, 1, InetAddress.getByName("127.0.0.1"))
                activeServer = server
                val tcpPort = server.localPort
                val redirectUri = "http://127.0.0.1:$tcpPort/auth/callback"
                val requestedClientId = clientId?.trim().orEmpty()
                val loginUrl = buildAuthorizeUrl(requestedClientId, extHostId, redirectUri, state, challenge)
                activity.runOnUiThread {
                    CustomTabLauncher().openInBrowser(activity, loginUrl)
                }
                server.soTimeout = LOGIN_TIMEOUT_MS.toInt()
                val socket: Socket = server.accept()
                val reqLine = socket.getInputStream().bufferedReader(StandardCharsets.UTF_8).readLine().orEmpty()
                val target = reqLine.split(" ").getOrNull(1).orEmpty()
                val queryStr = target.substringAfter('?', "")
                val params = HashMap<String, String>()
                for (pair in queryStr.split('&')) {
                    val idx = pair.indexOf('=')
                    if (idx > 0) {
                        params[URLDecoder.decode(pair.substring(0, idx), "UTF-8")] =
                            URLDecoder.decode(pair.substring(idx + 1), "UTF-8")
                    }
                }
                val cbState = params["state"].orEmpty()
                val cbError = params["error"].orEmpty().trim()
                val cbCode = params["code"].orEmpty().trim()
                val cbClientId = params["client_id"].orEmpty().trim()
                val htmlBody = if (MessageDigest.isEqual(cbState.toByteArray(), state.toByteArray()) && cbError.isEmpty() && cbCode.isNotEmpty()) {
                    "<html><head><meta charset=\"utf-8\"><title>Signed in with ChatGPT</title></head><body style=\"font-family:system-ui;background:#0f0f12;color:#f4f4f5;padding:32px;text-align:center\"><h2>Signed in with ChatGPT</h2><p>You can return to Paragrav now.</p></body></html>"
                } else {
                    "<html><head><meta charset=\"utf-8\"><title>Sign-in failed</title></head><body style=\"font-family:system-ui;background:#0f0f12;color:#f4f4f5;padding:32px;text-align:center\"><h2>Sign-in failed</h2><p>Please restart sign-in from Paragrav.</p></body></html>"
                }
                val resp = "HTTP/1.1 200 OK\r\nContent-Type: text/html; charset=utf-8\r\nConnection: close\r\n\r\n$htmlBody"
                socket.getOutputStream().write(resp.toByteArray(StandardCharsets.UTF_8))
                socket.getOutputStream().flush()
                socket.close()
                if (!MessageDigest.isEqual(cbState.toByteArray(), state.toByteArray())) {
                    onResult(null, "Invalid OAuth state token.")
                    return@Thread
                }
                if (cbError.isNotEmpty()) {
                    onResult(null, params["error_description"]?.ifBlank { cbError } ?: cbError)
                    return@Thread
                }
                if (cbCode.isEmpty()) {
                    onResult(null, "Missing authorization code.")
                    return@Thread
                }
                val isDynamic = requestedClientId.isBlank() || requestedClientId == DYNAMIC_CLIENT_ID
                val exchangeClientId = cbClientId.ifEmpty { if (!isDynamic) requestedClientId else DYNAMIC_CLIENT_ID }
                val (status, body) = httpsPostForm(
                    DEFAULT_TOKEN_URL,
                    mapOf(
                        "grant_type" to "authorization_code",
                        "client_id" to exchangeClientId,
                        "code" to cbCode,
                        "redirect_uri" to redirectUri,
                        "code_verifier" to verifier,
                    ),
                )
                if (status !in 200..299) {
                    onResult(null, "ChatGPT token exchange failed (HTTP $status): ${redact(body.take(160), cbCode, verifier)}")
                    return@Thread
                }
                val tokObj = JSONObject(body)
                val accessToken = tokObj.optString("access_token", "").trim()
                if (accessToken.isEmpty()) {
                    onResult(null, "ChatGPT token exchange missing access_token.")
                    return@Thread
                }
                val refreshToken = tokObj.optString("refresh_token", "").trim()
                val idToken = tokObj.optString("id_token", "").trim()
                val expiresIn = tokObj.optLong("expires_in", 0L)
                val expiresAt = parseExpiresAt(tokObj.opt("expires_at")).ifEmpty {
                    if (expiresIn > 0L) isoFromEpochSeconds(System.currentTimeMillis() / 1000L + expiresIn) else ""
                }
                val earliest = parseEarliestRefresh(tokObj.opt("earliest_refresh_at"))

                val claims = decodeJwtClaimsUnverified(idToken)
                val authObj = claims?.optJSONObject("https://api.openai.com/auth")
                val userId = claims?.optString("sub", "").orEmpty().ifEmpty { authObj?.optString("chatgpt_user_id", "").orEmpty() }
                val email = claims?.optString("email", "").orEmpty()
                val userName = claims?.optString("name", "").orEmpty()
                val planType = authObj?.optString("chatgpt_plan_type", "").orEmpty()
                var finalClientId = cbClientId.ifEmpty { if (!isDynamic) requestedClientId else "" }
                if (finalClientId.isEmpty()) {
                    val aud = claims?.opt("aud")
                    finalClientId = when (aud) {
                        is String -> aud.trim()
                        is JSONArray -> aud.optString(0, "").trim()
                        else -> ""
                    }
                }
                if (finalClientId == DYNAMIC_CLIENT_ID) finalClientId = ""

                val (models, valErr) = validateAccessToken(accessToken, DEFAULT_MODELS_URL)
                if (valErr != null) {
                    onResult(null, "ChatGPT sign-in succeeded but API validation failed: $valErr")
                    return@Thread
                }
                val creds = Credentials(
                    authMode = "oauth",
                    apiKey = accessToken,
                    refreshToken = refreshToken,
                    tokenExpiresAt = expiresAt,
                    earliestRefreshAt = earliest,
                    oauthClientId = finalClientId,
                    email = email,
                    userId = userId,
                    userName = userName,
                    planType = planType,
                    authenticatedAt = isoFromEpochSeconds(System.currentTimeMillis() / 1000L),
                )
                val cfg = AiModelManager.getConfig(appCtx)
                saveAccountInConfig(cfg, creds, null, models)
                AiModelManager.saveConfigJson(appCtx, cfg.toString())
                onResult(creds, null)
            } catch (e: Exception) {
                onResult(null, redact(e.message ?: "ChatGPT OAuth login failed", verifier, extHostId))
            } finally {
                try { server?.close() } catch (_: Exception) {}
                activeServer = null
                browserLoginInProgress.set(false)
            }
        }, "ChatGptOAuthLogin").start()
    }

    @JvmStatic
    fun openConsoleLogin(activity: Activity?, onResult: (Boolean) -> Unit) {
        val opened = CustomTabLauncher().openInBrowser(activity, DEFAULT_CONSOLE_URL)
        onResult(opened)
    }
}

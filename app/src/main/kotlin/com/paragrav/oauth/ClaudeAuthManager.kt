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
import java.io.InputStream
import java.net.URL
import java.nio.charset.StandardCharsets
import java.security.MessageDigest
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale
import java.util.TimeZone
import javax.net.ssl.HttpsURLConnection

/**
 * Manages official Claude Console API key accounts for Paragrav (`providerId = "anthropic"`).
 *
 * Consumer claude.ai subscription OAuth is intentionally NOT supported per Anthropic policy
 * (subscription OAuth tokens are prohibited for third-party apps). Only OpenAI/Claude Console
 * API keys (`sk-ant-...`) validated via `GET https://api.anthropic.com/v1/models` are accepted.
 */
object ClaudeAuthManager {

    private const val TAG = "ClaudeAuth"
    private const val MAX_AUTH_RESPONSE_BYTES = 512 * 1024
    private const val AUTH_TIMEOUT_MS = 10_000
    const val DEFAULT_API_BASE_URL = "https://api.anthropic.com/v1"
    const val DEFAULT_MODELS_URL = "https://api.anthropic.com/v1/models"
    const val DEFAULT_CONSOLE_URL = "https://console.anthropic.com/settings/keys"

    data class Credentials(
        val apiKey: String,
        val email: String = "",
        val userName: String = "",
        val keyName: String = "",
        val orgId: String = "",
        val authenticatedAt: String = "",
    )

    data class Account(
        val id: String,
        val name: String,
        val email: String = "",
        val keyName: String = "",
        val orgId: String = "",
        val authenticatedAt: String = "",
        val active: Boolean = false,
        val enabled: Boolean = true,
        val priority: Int = 0,
    )

    private fun redact(text: String, secret: String): String {
        if (secret.isBlank()) return text
        return text.replace(secret, "[REDACTED]")
    }

    @JvmStatic
    fun getSavedAccounts(context: Context?): List<Account> {
        if (context == null) return emptyList()
        val cfg = AiModelManager.getConfig(context)
        val activeId = cfg.optString("activeProfileId", "")
        val activeProvider = cfg.optString("activeProvider", "")
        val hybridActive = !"anthropic".equals(activeProvider, ignoreCase = true) || activeId.isEmpty()
        val out = ArrayList<Account>()
        for (spec in AiProfileStore.extractSpecs(cfg)) {
            if (!"anthropic".equals(spec.providerId, ignoreCase = true) || spec.apiKey.isEmpty()) continue
            val raw = spec.rawJson ?: JSONObject()
            out.add(
                Account(
                    id = spec.id,
                    name = spec.name.ifBlank { "Claude Account" },
                    email = raw.optString("anthropicEmail", raw.optString("email", "")).trim(),
                    keyName = raw.optString("anthropicKeyName", "").trim(),
                    orgId = raw.optString("anthropicOrgId", "").trim(),
                    authenticatedAt = raw.optString("anthropicAuthenticatedAt", "").trim(),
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
    internal fun buildAccountsStatusJsonFromConfig(cfg: JSONObject): String {
        val root = JSONObject()
        try {
            val activeId = cfg.optString("activeProfileId", "")
            val activeProvider = cfg.optString("activeProvider", "")
            val hybridActive = !"anthropic".equals(activeProvider, ignoreCase = true) || activeId.isEmpty()
            val out = ArrayList<Account>()
            for (spec in AiProfileStore.extractSpecs(cfg)) {
                if (!"anthropic".equals(spec.providerId, ignoreCase = true) || spec.apiKey.isEmpty()) continue
                val raw = spec.rawJson ?: JSONObject()
                out.add(
                    Account(
                        id = spec.id,
                        name = spec.name.ifBlank { "Claude Account" },
                        email = raw.optString("anthropicEmail", raw.optString("email", "")).trim(),
                        keyName = raw.optString("anthropicKeyName", "").trim(),
                        orgId = raw.optString("anthropicOrgId", "").trim(),
                        authenticatedAt = raw.optString("anthropicAuthenticatedAt", "").trim(),
                        active = spec.id == activeId && !hybridActive,
                        enabled = spec.enabled,
                        priority = spec.priority,
                    ),
                )
            }
            out.sortBy { it.priority }
            val active = out.firstOrNull { it.active }
            root.put("ok", true)
            root.put("activeAccountId", active?.id ?: "")
            root.put("activeAccountName", active?.name ?: "")
            root.put("connected", active != null)
            root.put("signedIn", active != null)
            root.put("policyNotice", "Claude Pro/Max/Team consumer OAuth is not supported by Anthropic for third-party apps; use an official Claude Console API key.")
            val arr = JSONArray()
            for (a in out) {
                arr.put(
                    JSONObject()
                        .put("id", a.id)
                        .put("name", a.name)
                        .put("email", a.email)
                        .put("keyName", a.keyName)
                        .put("orgId", a.orgId)
                        .put("authenticatedAt", a.authenticatedAt)
                        .put("active", a.active)
                        .put("enabled", a.enabled)
                        .put("priority", a.priority),
                )
            }
            root.put("accounts", arr)
        } catch (e: Exception) {
            root.put("ok", false)
            root.put("error", e.message ?: "Failed to load Claude accounts")
        }
        return root.toString()
    }

    @JvmStatic
    fun getAccountsStatusJson(context: Context?): String {
        val cfg = if (context != null) AiModelManager.getConfig(context) else JSONObject()
        return buildAccountsStatusJsonFromConfig(cfg)
    }

    private fun parseModelsJson(body: String): JSONArray {
        val out = JSONArray()
        val parsed = try { JSONObject(body) } catch (_: Exception) { return out }
        val dataArr = parsed.optJSONArray("data") ?: return out
        val seen = HashSet<String>()
        for (i in 0 until dataArr.length()) {
            val m = dataArr.optJSONObject(i) ?: continue
            val id = m.optString("id", "").trim()
            if (id.isEmpty() || !seen.add(id)) continue
            val disp = m.optString("display_name", m.optString("displayName", id)).ifBlank { id }
            val maxCtx = m.optLong("max_tokens", 200000L).takeIf { it > 0L } ?: 200000L
            val thinking = AiProfileStore.isReasoningModelId(id)
            val item = JSONObject()
                .put("modelId", id)
                .put("displayName", disp)
                .put("supportsThinking", thinking)
                .put("enabled", true)
                .put("maxTokens", maxCtx)
                .put("maxOutputTokens", if (id.lowercase(Locale.US).contains("haiku")) 8192L else 64000L)
            if (thinking) {
                item.put("supportedEfforts", JSONArray().put("none").put("low").put("medium").put("high"))
                item.put("defaultEffort", "medium")
            }
            out.put(item)
        }
        return out
    }

    @JvmStatic
    internal fun validateApiKey(
        baseUrl: String = DEFAULT_API_BASE_URL,
        apiKey: String,
    ): Pair<JSONArray?, String?> {
        val key = apiKey.trim()
        if (key.isEmpty()) return Pair(null, "Claude API key cannot be empty.")
        val cleanBase = AiProfileStore.trimTrailingSlashes(baseUrl.ifBlank { DEFAULT_API_BASE_URL })
        if (!cleanBase.startsWith("https://")) return Pair(null, "Claude validation requires https://.")
        val modelsUrl = if (cleanBase.endsWith("/models")) {
            cleanBase
        } else if (cleanBase.endsWith("/v1")) {
            "$cleanBase/models"
        } else {
            "$cleanBase/v1/models"
        }
        return try {
            val conn = URL(modelsUrl).openConnection() as HttpsURLConnection
            conn.requestMethod = "GET"
            conn.instanceFollowRedirects = false
            conn.connectTimeout = AUTH_TIMEOUT_MS
            conn.readTimeout = AUTH_TIMEOUT_MS
            conn.setRequestProperty("Accept", "application/json")
            conn.setRequestProperty("anthropic-version", "2023-06-01")
            conn.setRequestProperty("x-api-key", key)
            val host = URL(modelsUrl).host?.lowercase(Locale.US) ?: ""
            if (host != "api.anthropic.com") {
                conn.setRequestProperty("Authorization", "Bearer $key")
            }
            val status = conn.responseCode
            val stream: InputStream? = if (status in 200..299) conn.inputStream else conn.errorStream
            val body = readLimited(stream, MAX_AUTH_RESPONSE_BYTES)
            conn.disconnect()
            if (status == 401 || status == 403) return Pair(null, "Claude API key rejected (HTTP $status).")
            if (status !in 200..299) {
                return Pair(null, "Claude key validation failed (HTTP $status): ${redact(body.take(160), key)}")
            }
            Pair(parseModelsJson(body), null)
        } catch (e: Exception) {
            Pair(null, redact("Claude key validation error: ${e.message ?: e.toString()}", key))
        }
    }

    private fun readLimited(stream: InputStream?, maxBytes: Int): String {
        if (stream == null) return ""
        return try {
            stream.use { inp ->
                val out = ByteArrayOutputStream()
                val buf = ByteArray(4096)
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

    private fun defaultModelsArray(): JSONArray {
        return JSONArray()
            .put(JSONObject().put("modelId", "claude-sonnet-4-5-20250929").put("displayName", "Claude 4.5 Sonnet").put("supportsThinking", true).put("enabled", true).put("maxTokens", 200000L).put("maxOutputTokens", 64000L).put("supportedEfforts", JSONArray().put("none").put("low").put("medium").put("high")).put("defaultEffort", "medium"))
            .put(JSONObject().put("modelId", "claude-sonnet-4-20250514").put("displayName", "Claude 4 Sonnet").put("supportsThinking", true).put("enabled", true).put("maxTokens", 200000L).put("maxOutputTokens", 64000L).put("supportedEfforts", JSONArray().put("none").put("low").put("medium").put("high")).put("defaultEffort", "medium"))
            .put(JSONObject().put("modelId", "claude-opus-4-20250514").put("displayName", "Claude 4 Opus").put("supportsThinking", true).put("enabled", true).put("maxTokens", 200000L).put("maxOutputTokens", 32000L).put("supportedEfforts", JSONArray().put("none").put("low").put("medium").put("high")).put("defaultEffort", "medium"))
            .put(JSONObject().put("modelId", "claude-3-7-sonnet-latest").put("displayName", "Claude 3.7 Sonnet").put("supportsThinking", true).put("enabled", true).put("maxTokens", 200000L).put("maxOutputTokens", 64000L).put("supportedEfforts", JSONArray().put("none").put("low").put("medium").put("high")).put("defaultEffort", "medium"))
            .put(JSONObject().put("modelId", "claude-3-5-haiku-latest").put("displayName", "Claude 3.5 Haiku").put("supportsThinking", false).put("enabled", true).put("maxTokens", 200000L).put("maxOutputTokens", 8192L))
    }

    @JvmStatic
    internal fun saveAccountInConfig(
        cfg: JSONObject,
        creds: Credentials,
        label: String?,
        discoveredModels: JSONArray?,
    ): String {
        val modelsArr = if (discoveredModels != null && discoveredModels.length() > 0) discoveredModels else defaultModelsArray()
        val cleanLabel = label?.trim().orEmpty()
        val key = creds.apiKey.trim()
        val profiles = cfg.optJSONArray("profiles") ?: JSONArray().also { cfg.put("profiles", it) }
        var target: JSONObject? = null
        var anthropicCount = 0
        for (i in 0 until profiles.length()) {
            val p = profiles.optJSONObject(i) ?: continue
            if (!"anthropic".equals(p.optString("providerId", ""), ignoreCase = true)) continue
            anthropicCount++
            if (target == null && p.optString("apiKey", "").trim() == key) {
                target = p
            }
        }
        if (target == null) {
            val hash = MessageDigest.getInstance("SHA-256")
                .digest((key + ":" + cleanLabel).toByteArray(StandardCharsets.UTF_8))
                .take(5).joinToString("") { String.format(Locale.US, "%02x", it) }
            target = JSONObject()
                .put("id", "prof_claude_$hash")
                .put("name", if (cleanLabel.isNotEmpty()) cleanLabel else "Claude Account")
                .put("providerId", "anthropic")
                .put("apiKey", key)
                .put("baseUrl", DEFAULT_API_BASE_URL)
                .put("wireProtocol", "anthropic")
                .put("enabled", true)
                .put("priority", anthropicCount)
                .put("models", modelsArr)
            profiles.put(target)
        } else {
            if (cleanLabel.isNotEmpty()) target.put("name", cleanLabel)
            target.put("apiKey", key)
            target.put("baseUrl", DEFAULT_API_BASE_URL)
            target.put("wireProtocol", "anthropic")
            target.put("enabled", true)
            target.put("models", modelsArr)
        }
        if (creds.email.isNotEmpty()) target.put("anthropicEmail", creds.email)
        if (creds.keyName.isNotEmpty()) target.put("anthropicKeyName", creds.keyName)
        if (creds.orgId.isNotEmpty()) target.put("anthropicOrgId", creds.orgId)
        if (creds.authenticatedAt.isNotEmpty()) target.put("anthropicAuthenticatedAt", creds.authenticatedAt)
        var nextPrio = 0
        for (i in 0 until profiles.length()) {
            val p = profiles.optJSONObject(i) ?: continue
            if ("anthropic".equals(p.optString("providerId", ""), ignoreCase = true)) {
                p.put("priority", nextPrio++)
            }
        }
        cfg.put("activeProvider", "anthropic")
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
        if (key.isEmpty()) return Pair(null, "Claude API key cannot be empty.")
        var models: JSONArray? = null
        if (validateOnline) {
            val (m, err) = validateApiKey(DEFAULT_API_BASE_URL, key)
            if (err != null) return Pair(null, err)
            models = m
        }
        val creds = Credentials(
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
            if ("anthropic".equals(p.optString("providerId", ""), ignoreCase = true) && p.optString("id", "") == id) {
                p.put("enabled", true)
                found = true
                break
            }
        }
        if (!found) return false
        cfg.put("activeProvider", "anthropic")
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
            if ("anthropic".equals(p.optString("providerId", ""), ignoreCase = true) && p.optString("id", "") == id) {
                removed = true
                continue
            }
            kept.put(p)
        }
        if (!removed) return false
        cfg.put("profiles", kept)
        if (cfg.optString("activeProfileId", "") == id) {
            cfg.put("activeProfileId", "")
            if ("anthropic".equals(cfg.optString("activeProvider", ""), ignoreCase = true)) {
                cfg.put("activeProvider", "gemini")
            }
        }
        AiModelManager.saveConfigJson(context, cfg.toString())
        return true
    }

    @JvmStatic
    fun applyClaudeConfigChange(context: Context?): Boolean {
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

    @JvmStatic
    fun openConsoleLogin(activity: Activity?, onResult: (Boolean) -> Unit) {
        val opened = CustomTabLauncher().openInBrowser(activity, DEFAULT_CONSOLE_URL)
        onResult(opened)
    }
}

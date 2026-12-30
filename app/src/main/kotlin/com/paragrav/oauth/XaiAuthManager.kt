package com.paragrav.oauth

import android.app.Activity
import android.content.Context
import android.util.Log
import com.paragrav.ai.AiModelManager
import com.paragrav.ai.AiProfileStore
import com.paragrav.ai.CloudCodeHybridProxy
import com.paragrav.core.CoreLauncher
import com.paragrav.core.CoreRuntimeState
import com.paragrav.core.CoreServerService
import org.json.JSONArray
import org.json.JSONObject
import java.io.ByteArrayOutputStream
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
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicReference
import javax.net.ssl.HttpsURLConnection

/**
 * Manages official, safe xAI (Grok Build) account authentication for Paragrav:
 * 1. Official xAI API Key (`xai-...`) validated via `GET https://api.x.ai/v1/models`
 * 2. Official OAuth 2.0 Authorization Code + PKCE (S256) against user-registered xAI OAuth
 *    Applications (`oauth_client_...`) using `https://auth.x.ai` discovery.
 *
 * Tokens are refreshed automatically before expiry without restarting core, and secrets are
 * never exposed in status JSON or UI payloads.
 */
object XaiAuthManager {

    private const val TAG = "XaiAuth"
    const val DEFAULT_API_BASE_URL = "https://api.x.ai/v1"
    const val DEFAULT_MODELS_URL = "https://api.x.ai/v1/models"
    const val DEFAULT_CONSOLE_URL = "https://console.x.ai"
    const val DEFAULT_MANAGEMENT_API_URL = "https://management-api.x.ai"
    const val DEFAULT_OAUTH_ISSUER = "https://auth.x.ai"
    const val DEFAULT_OAUTH_SCOPES = "openid profile email offline_access"

    private const val AUTH_TIMEOUT_MS = 10_000
    private const val LOGIN_TIMEOUT_MS = 3 * 60 * 1000L
    private const val REFRESH_SKEW_MS = 60_000L
    private const val MAX_AUTH_RESPONSE_BYTES = 1024 * 1024

    data class Credentials(
        val authMode: String = "api_key",
        val apiKey: String,
        val refreshToken: String = "",
        val tokenExpiresAt: String = "",
        val oauthClientId: String = "",
        val oauthClientSecret: String = "",
        val oauthIssuer: String = "",
        val oauthAuthorizeUrl: String = "",
        val oauthTokenUrl: String = "",
        val oauthUserinfoUrl: String = "",
        val oauthScopes: String = "",
        val email: String = "",
        val userId: String = "",
        val userName: String = "",
        val keyName: String = "",
        val authenticatedAt: String = "",
    )

    data class Endpoints(
        val issuer: String,
        val authorizeUrl: String,
        val tokenUrl: String,
        val userinfoUrl: String,
    )

    data class Account(
        val id: String,
        val name: String,
        val authMode: String = "api_key",
        val email: String = "",
        val userId: String = "",
        val keyName: String = "",
        val authenticatedAt: String = "",
        val tokenExpiresAt: String = "",
        val hasRefreshToken: Boolean = false,
        val hasClientSecret: Boolean = false,
        val clientId: String = "",
        val scopes: String = "",
        val issuer: String = "",
        val teamId: String = "",
        val hasManagementKey: Boolean = false,
        val active: Boolean = false,
        val enabled: Boolean = true,
        val priority: Int = 0,
    )

    data class QuotaStatus(
        val ok: Boolean = false,
        val fetchedAtMs: Long = 0L,
        val teamId: String = "",
        val prepaidBalanceCents: Long = 0L,
        val prepaidBalanceUsd: Double = 0.0,
        val monthSpendUsd: Double = 0.0,
        val hasMonthSpend: Boolean = false,
        val currency: String = "USD",
        val periodLabel: String = "",
        val error: String = "",
        val usageError: String = "",
    ) {
        fun toJson(): JSONObject {
            val obj = JSONObject()
                .put("ok", ok)
                .put("fetchedAtMs", fetchedAtMs)
                .put("prepaidBalanceCents", prepaidBalanceCents)
                .put("prepaidBalanceUsd", prepaidBalanceUsd)
                .put("monthSpendUsd", monthSpendUsd)
                .put("hasMonthSpend", hasMonthSpend)
                .put("currency", currency)
            if (teamId.isNotEmpty()) obj.put("teamId", teamId)
            if (periodLabel.isNotEmpty()) obj.put("periodLabel", periodLabel)
            if (error.isNotEmpty()) obj.put("error", error)
            if (usageError.isNotEmpty()) obj.put("usageError", usageError)
            return obj
        }
    }

    private val quotaCache = ConcurrentHashMap<String, QuotaStatus>()

    @Volatile private var activeServer: ServerSocket? = null
    @Volatile private var activeCancelled = AtomicBoolean(false)
    @Volatile private var browserLoginInProgress = AtomicBoolean(false)
    private val refreshLocks = ConcurrentHashMap<String, Any>()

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
        if (CoreLauncher.isReservedLoopbackPort(port)) {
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
    internal fun getSavedAccountsFromConfig(cfg: JSONObject): List<Account> {
        val activeId = cfg.optString("activeProfileId", "")
        val activeProvider = cfg.optString("activeProvider", "")
        val hybridActive = !"xai".equals(activeProvider, ignoreCase = true) || activeId.isEmpty()
        val out = ArrayList<Account>()
        for (spec in AiProfileStore.extractSpecs(cfg)) {
            if (!"xai".equals(spec.providerId, ignoreCase = true) || spec.apiKey.isEmpty()) continue
            val raw = spec.rawJson ?: JSONObject()
            val authMode = raw.optClean("xaiAuthMode").ifBlank { "api_key" }.lowercase(Locale.US)
            val email = raw.optClean("xaiEmail").ifBlank { raw.optClean("email") }
            val userId = raw.optClean("xaiUserId").ifBlank { raw.optClean("userId") }
            val keyName = raw.optClean("xaiKeyName")
            val authAt = raw.optClean("xaiAuthenticatedAt")
            val expiresAt = raw.optClean("xaiTokenExpiresAt")
            val hasRefresh = raw.optClean("xaiRefreshToken").isNotEmpty()
            val hasSecret = raw.optClean("xaiOAuthClientSecret").isNotEmpty()
            val clientId = raw.optClean("xaiOAuthClientId")
            val scopes = raw.optClean("xaiOAuthScopes")
            val issuer = raw.optClean("xaiOAuthIssuer")
            out.add(
                Account(
                    id = spec.id,
                    name = spec.name.ifBlank { "xAI Account" },
                    authMode = authMode,
                    email = email,
                    userId = userId,
                    keyName = keyName,
                    authenticatedAt = authAt,
                    tokenExpiresAt = expiresAt,
                    hasRefreshToken = hasRefresh,
                    hasClientSecret = hasSecret,
                    clientId = clientId,
                    scopes = scopes,
                    issuer = issuer,
                    teamId = raw.optClean("xaiTeamId"),
                    hasManagementKey = raw.optClean("xaiManagementKey").isNotEmpty(),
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
                val item = JSONObject()
                    .put("id", a.id)
                    .put("name", a.name)
                    .put("authMode", a.authMode)
                    .put("email", a.email)
                    .put("userId", a.userId)
                    .put("keyName", a.keyName)
                    .put("authenticatedAt", a.authenticatedAt)
                    .put("tokenExpiresAt", a.tokenExpiresAt)
                    .put("hasRefreshToken", a.hasRefreshToken)
                    .put("hasClientSecret", a.hasClientSecret)
                    .put("clientId", a.clientId)
                    .put("scopes", a.scopes)
                    .put("issuer", a.issuer)
                    .put("teamId", a.teamId)
                    .put("hasManagementKey", a.hasManagementKey)
                    .put("active", a.active)
                    .put("enabled", a.enabled)
                    .put("priority", a.priority)
                val cached = quotaCache[a.id]
                if (cached != null) {
                    item.put("quota", cached.toJson())
                }
                arr.put(item)
            }
            root.put("accounts", arr)
        } catch (e: Exception) {
            try {
                root.put("ok", false)
                root.put("error", e.message ?: "Failed to load xAI accounts")
            } catch (_: Exception) {
            }
        }
        return root.toString()
    }

    @JvmStatic
    fun getAccountsStatusJson(context: Context?): String {
        val cfg = if (context != null) AiModelManager.getConfig(context) else JSONObject()
        return buildAccountsStatusJsonFromConfig(cfg)
    }

    private fun ensureXaiModels(cfg: JSONObject): JSONArray {
        val existing = cfg.optJSONObject("providers")
            ?.optJSONObject("xai")
            ?.optJSONArray("models")
        if (existing != null && existing.length() > 0) return existing
        return buildDefaultModelsArray()
    }

    private fun normalizeXaiIdentity(rawEmail: String?, userName: String?, userId: String?, apiKey: String): String {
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
        return "xai-$snapshot"
    }

    private fun findMatchingXaiProfile(
        profiles: JSONArray,
        creds: Credentials,
        email: String,
        userId: String,
    ): JSONObject? {
        val apiKey = creds.apiKey.trim()
        val cleanEmail = email.trim()
        val cleanUserId = userId.trim()

        if (apiKey.isNotEmpty()) {
            for (i in 0 until profiles.length()) {
                val p = profiles.optJSONObject(i) ?: continue
                if (!"xai".equals(p.optString("providerId", ""), ignoreCase = true)) continue
                if (p.optClean("apiKey") == apiKey) return p
            }
        }
        for (i in 0 until profiles.length()) {
            val p = profiles.optJSONObject(i) ?: continue
            if (!"xai".equals(p.optString("providerId", ""), ignoreCase = true)) continue
            val pUser = p.optClean("xaiUserId")
            val pEmail = p.optClean("xaiEmail")
            if (pUser.isEmpty() && pEmail.isEmpty()) continue
            if (cleanUserId.isNotEmpty() && pUser.isNotEmpty()) {
                if (pUser == cleanUserId) return p
            } else if (cleanEmail.isNotEmpty() && pEmail.isNotEmpty() &&
                pEmail.equals(cleanEmail, ignoreCase = true)
            ) {
                return p
            }
        }
        return null
    }

    internal fun upsertCredentialsInConfig(
        cfg: JSONObject,
        creds: Credentials,
        enableByok: Boolean = true,
        emailOverride: String? = null,
        userIdOverride: String? = null,
        keyNameOverride: String? = null,
    ): JSONObject {
        val cleanApiKey = creds.apiKey.trim()
        val authMode = creds.authMode.trim().lowercase(Locale.US).ifBlank { "api_key" }
        val resolvedUserId = userIdOverride?.trim().orEmpty().ifBlank { creds.userId.trim() }
        val resolvedEmail = emailOverride?.trim().orEmpty().ifBlank { creds.email.trim() }
        val identityKey = normalizeXaiIdentity(resolvedEmail, creds.userName, resolvedUserId, cleanApiKey)
        val resolvedUserName = creds.userName.trim().ifBlank {
            if (identityKey.isNotEmpty() && !identityKey.startsWith("xai-")) identityKey else ""
        }
        val displayName = when {
            resolvedEmail.isNotBlank() -> "xAI ($resolvedEmail)"
            resolvedUserName.isNotBlank() && !resolvedUserName.startsWith("xai-") -> "xAI ($resolvedUserName)"
            else -> "xAI Account"
        }
        val resolvedKeyName = keyNameOverride?.trim().orEmpty().ifBlank { creds.keyName.trim() }
        val authAt = creds.authenticatedAt.trim().ifBlank { nowIsoUtc() }

        val profiles = cfg.optJSONArray("profiles") ?: JSONArray().also { cfg.put("profiles", it) }
        val defaultModels = ensureXaiModels(cfg)
        val matched = findMatchingXaiProfile(profiles, creds, identityKey, resolvedUserId)
        val target: JSONObject
        if (matched != null) {
            target = matched
        } else {
            val profileId = "prof_xai_" + Integer.toHexString(identityKey.hashCode())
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
                put("models", JSONArray(defaultModels.toString()))
                put("enabled", true)
            }
            profiles.put(target)
        }
        target.put("name", displayName)
        target.put("providerId", "xai")
        target.put("apiKey", cleanApiKey)
        target.put("baseUrl", DEFAULT_API_BASE_URL)
        target.put("wireProtocol", "openai")
        target.put("enabled", true)
        if ((target.optJSONArray("models")?.length() ?: 0) == 0) {
            target.put("models", JSONArray(defaultModels.toString()))
        }
        target.put("xaiAuthMode", authMode)
        target.put("xaiEmail", identityKey)
        if (resolvedUserId.isNotEmpty()) target.put("xaiUserId", resolvedUserId)
        if (resolvedUserName.isNotEmpty()) target.put("xaiUserName", resolvedUserName)
        if (resolvedKeyName.isNotEmpty()) target.put("xaiKeyName", resolvedKeyName)
        target.put("xaiAuthenticatedAt", authAt)
        if (creds.refreshToken.isNotEmpty()) target.put("xaiRefreshToken", creds.refreshToken.trim())
        if (creds.tokenExpiresAt.isNotEmpty()) target.put("xaiTokenExpiresAt", creds.tokenExpiresAt.trim())
        if (creds.oauthClientId.isNotEmpty()) target.put("xaiOAuthClientId", creds.oauthClientId.trim())
        if (creds.oauthClientSecret.isNotEmpty()) target.put("xaiOAuthClientSecret", creds.oauthClientSecret.trim())
        if (creds.oauthIssuer.isNotEmpty()) target.put("xaiOAuthIssuer", creds.oauthIssuer.trim())
        if (creds.oauthAuthorizeUrl.isNotEmpty()) target.put("xaiOAuthAuthorizeUrl", creds.oauthAuthorizeUrl.trim())
        if (creds.oauthTokenUrl.isNotEmpty()) target.put("xaiOAuthTokenUrl", creds.oauthTokenUrl.trim())
        if (creds.oauthUserinfoUrl.isNotEmpty()) target.put("xaiOAuthUserinfoUrl", creds.oauthUserinfoUrl.trim())
        if (creds.oauthScopes.isNotEmpty()) target.put("xaiOAuthScopes", creds.oauthScopes.trim())
        for (i in 0 until profiles.length()) {
            profiles.optJSONObject(i)?.put("priority", i)
        }
        cfg.put("activeProfileId", target.optString("id", ""))
        cfg.put("activeProvider", "xai")
        if (enableByok) cfg.put("enabled", true)
        return cfg
    }

    @JvmStatic
    fun saveCredentialsAsProfile(
        context: Context,
        creds: Credentials,
        enableByok: Boolean = true,
        emailOverride: String? = null,
        userIdOverride: String? = null,
        keyNameOverride: String? = null,
    ): Boolean {
        return AiModelManager.updateConfigLocked(context) { cfg ->
            upsertCredentialsInConfig(
                cfg = cfg,
                creds = creds,
                enableByok = enableByok,
                emailOverride = emailOverride,
                userIdOverride = userIdOverride,
                keyNameOverride = keyNameOverride,
            )
        }
    }

    @JvmStatic
    fun applyXaiConfigChange(context: Context?): Boolean {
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
                !"xai".equals(target.optString("providerId", ""), ignoreCase = true) ||
                target.optString("apiKey", "").trim().isEmpty()
            ) {
                return@updateConfigLocked cfg
            }
            target.put("enabled", true)
            cfg.put("activeProfileId", id)
            cfg.put("activeProvider", "xai")
            if (enableByok) cfg.put("enabled", true)
            cfg
        }
    }

    @JvmStatic
    fun removeAccount(context: Context?, accountId: String?): Boolean {
        if (context == null || accountId.isNullOrBlank()) return false
        val id = accountId.trim()
        val ok = AiModelManager.updateConfigLocked(context) { cfg ->
            val profiles = cfg.optJSONArray("profiles") ?: return@updateConfigLocked cfg
            val kept = JSONArray()
            var removedActive = false
            val activeId = cfg.optString("activeProfileId", "")
            for (i in 0 until profiles.length()) {
                val p = profiles.optJSONObject(i) ?: continue
                val pId = p.optString("id", "")
                val isXai = "xai".equals(p.optString("providerId", ""), ignoreCase = true)
                if (isXai && pId == id) {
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
        if (ok) clearQuotaCache(id)
        return ok
    }

    private val xaiTeamIdPattern = Regex("^[A-Za-z0-9._-]{1,128}$")

    @JvmStatic
    fun validateTeamId(raw: String?): Pair<String?, String?> {
        val trimmed = raw?.trim().orEmpty()
        if (trimmed.isEmpty()) return Pair(null, "xAI team ID cannot be empty.")
        if (!xaiTeamIdPattern.matches(trimmed)) {
            return Pair(null, "Invalid xAI team ID \"$trimmed\": expected 1..128 alphanumeric/._- characters.")
        }
        return Pair(trimmed, null)
    }

    @JvmStatic
    fun getCachedQuota(accountId: String?): QuotaStatus? {
        val id = accountId?.trim().orEmpty()
        if (id.isEmpty()) return null
        return quotaCache[id]
    }

    @JvmStatic
    fun clearQuotaCache(accountId: String? = null) {
        val id = accountId?.trim().orEmpty()
        if (id.isEmpty()) quotaCache.clear() else quotaCache.remove(id)
    }

    @JvmStatic
    internal fun applyBillingConfigInConfig(
        cfg: JSONObject,
        accountId: String?,
        managementKey: String?,
        teamId: String?,
    ): Pair<Boolean, String?> {
        if (accountId.isNullOrBlank()) {
            return Pair(false, "xAI account not found.")
        }
        val id = accountId.trim()
        val key = managementKey?.trim().orEmpty()
        val teamRaw = teamId?.trim().orEmpty()
        var validatedTeam = ""
        if (teamRaw.isNotEmpty()) {
            val (cleanTeam, teamErr) = validateTeamId(teamRaw)
            if (teamErr != null || cleanTeam == null) {
                return Pair(false, teamErr ?: "Invalid xAI team ID.")
            }
            validatedTeam = cleanTeam
        }
        val profiles = cfg.optJSONArray("profiles")
        if (profiles == null) {
            return Pair(false, "xAI account not found.")
        }
        val target = findProfileById(profiles, id)
        if (target == null ||
            !"xai".equals(target.optString("providerId", ""), ignoreCase = true) ||
            target.optString("apiKey", "").trim().isEmpty()
        ) {
            return Pair(false, "xAI account not found.")
        }
        if (validatedTeam.isEmpty() && key.isEmpty()) {
            target.remove("xaiTeamId")
            target.remove("xaiManagementKey")
            return Pair(true, null)
        }
        if (validatedTeam.isEmpty()) {
            return Pair(false, "Team ID is required when configuring xAI Management API billing.")
        }
        target.put("xaiTeamId", validatedTeam)
        if (key.isNotEmpty()) {
            target.put("xaiManagementKey", key)
        }
        return Pair(true, null)
    }

    @JvmStatic
    fun saveBillingConfig(
        context: Context?,
        accountId: String?,
        managementKey: String?,
        teamId: String?,
    ): Pair<Boolean, String?> {
        if (context == null || accountId.isNullOrBlank()) {
            return Pair(false, "xAI account not found.")
        }
        val id = accountId.trim()
        var result: Pair<Boolean, String?> = Pair(false, "xAI account not found.")
        AiModelManager.updateConfigLocked(context) { cfg ->
            val res = applyBillingConfigInConfig(cfg, id, managementKey, teamId)
            result = res
            cfg
        }
        if (result.first) {
            clearQuotaCache(id)
        }
        return result
    }

    private fun parseJsonCents(raw: Any?): Long? {
        if (raw == null || raw == JSONObject.NULL) return null
        return when (raw) {
            is Number -> kotlin.math.round(raw.toDouble()).toLong()
            is String -> {
                val s = raw.trim()
                if (s.isEmpty()) null else s.toLongOrNull() ?: s.toDoubleOrNull()?.let { kotlin.math.round(it).toLong() }
            }
            else -> null
        }
    }

    @JvmStatic
    fun fetchQuota(
        managementKey: String,
        teamId: String,
        managementBaseUrl: String = DEFAULT_MANAGEMENT_API_URL,
    ): QuotaStatus {
        val nowMs = System.currentTimeMillis()
        val utc = TimeZone.getTimeZone("UTC")
        val periodStartFmt = SimpleDateFormat("yyyy-MM-dd HH:mm:ss", Locale.US).apply { timeZone = utc }
        val periodLabelFmt = SimpleDateFormat("yyyy-MM", Locale.US).apply { timeZone = utc }
        val periodEndFmt = SimpleDateFormat("yyyy-MM-dd HH:mm:ss", Locale.US).apply { timeZone = utc }
        val nowDate = Date(nowMs)
        val periodLabel = "${periodLabelFmt.format(nowDate)} UTC"
        val key = managementKey.trim()
        if (key.isEmpty()) {
            return QuotaStatus(ok = false, fetchedAtMs = nowMs, teamId = teamId.trim(), currency = "USD", periodLabel = periodLabel, error = "xAI Management API key cannot be empty.")
        }
        val (cleanTeam, teamErr) = validateTeamId(teamId)
        if (teamErr != null || cleanTeam == null) {
            return QuotaStatus(ok = false, fetchedAtMs = nowMs, teamId = teamId.trim(), currency = "USD", periodLabel = periodLabel, error = teamErr ?: "Invalid xAI team ID.")
        }
        val base = AiProfileStore.trimTrailingSlashes(managementBaseUrl.ifBlank { DEFAULT_MANAGEMENT_API_URL })
        val calStart = java.util.Calendar.getInstance(utc).apply {
            timeInMillis = nowMs
            set(java.util.Calendar.DAY_OF_MONTH, 1)
            set(java.util.Calendar.HOUR_OF_DAY, 0)
            set(java.util.Calendar.MINUTE, 0)
            set(java.util.Calendar.SECOND, 0)
            set(java.util.Calendar.MILLISECOND, 0)
        }
        val calEnd = java.util.Calendar.getInstance(utc).apply {
            timeInMillis = nowMs
            add(java.util.Calendar.DAY_OF_MONTH, 1)
            set(java.util.Calendar.HOUR_OF_DAY, 0)
            set(java.util.Calendar.MINUTE, 0)
            set(java.util.Calendar.SECOND, 0)
            set(java.util.Calendar.MILLISECOND, 0)
        }
        val startTime = periodStartFmt.format(Date(calStart.timeInMillis))
        val endTime = periodEndFmt.format(Date(calEnd.timeInMillis))

        var conn: HttpsURLConnection? = null
        var ok = false
        var error = ""
        var usageError = ""
        var cents = 0L
        var balanceUsd = 0.0
        var monthSpend = 0.0
        var hasMonthSpend = false

        try {
            val encTeam = URLEncoder.encode(cleanTeam, "UTF-8").replace("+", "%20")
            val balUrl = URL("$base/v1/billing/teams/$encTeam/prepaid/balance")
            conn = (balUrl.openConnection() as? HttpsURLConnection) ?: return QuotaStatus(
                ok = false, fetchedAtMs = nowMs, teamId = cleanTeam, currency = "USD", periodLabel = periodLabel, error = "HTTPS connection required."
            )
            conn.requestMethod = "GET"
            conn.instanceFollowRedirects = false
            conn.connectTimeout = 8000
            conn.readTimeout = 10000
            conn.setRequestProperty("Accept", "application/json")
            conn.setRequestProperty("Authorization", "Bearer $key")
            val balStatus = conn.responseCode
            val balStream = if (balStatus in 200..299) conn.inputStream else conn.errorStream
            val balBody = readBoundedUtf8(balStream)
            if (balStatus !in 200..299) {
                val prev = redact(if (balBody.length > 140) balBody.take(140) + "..." else balBody, key)
                error = "xAI balance query failed (HTTP $balStatus): $prev"
            } else {
                val balObj = JSONObject(balBody)
                val totalObj = balObj.optJSONObject("total")
                val parsedCents = parseJsonCents(totalObj?.opt("val") ?: balObj.opt("total"))
                if (parsedCents != null) {
                    cents = parsedCents
                    balanceUsd = parsedCents / 100.0
                    ok = true
                } else {
                    error = "xAI balance response missing total.val"
                }
            }
        } catch (e: Exception) {
            error = redact("xAI balance query failed: ${e.message ?: "network error"}", key)
        } finally {
            try {
                conn?.disconnect()
            } catch (_: Throwable) {
            }
        }

        if (ok) {
            var usageConn: HttpsURLConnection? = null
            try {
                val encTeam = URLEncoder.encode(cleanTeam, "UTF-8").replace("+", "%20")
                val usageUrl = URL("$base/v1/billing/teams/$encTeam/usage")
                val payload = JSONObject().apply {
                    put(
                        "analyticsRequest",
                        JSONObject().apply {
                            put(
                                "timeRange",
                                JSONObject().apply {
                                    put("startTime", startTime)
                                    put("endTime", endTime)
                                    put("timezone", "Etc/GMT")
                                },
                            )
                            put("timeUnit", "TIME_UNIT_DAY")
                            put("values", org.json.JSONArray().put(JSONObject().apply {
                                put("name", "usd")
                                put("aggregation", "AGGREGATION_SUM")
                            }))
                            put("groupBy", org.json.JSONArray())
                            put("filters", org.json.JSONArray())
                        },
                    )
                }.toString().toByteArray(StandardCharsets.UTF_8)
                usageConn = (usageUrl.openConnection() as? HttpsURLConnection) ?: throw IllegalStateException("HTTPS required")
                usageConn.requestMethod = "POST"
                usageConn.instanceFollowRedirects = false
                usageConn.doOutput = true
                usageConn.connectTimeout = 8000
                usageConn.readTimeout = 10000
                usageConn.setRequestProperty("Content-Type", "application/json")
                usageConn.setRequestProperty("Accept", "application/json")
                usageConn.setRequestProperty("Authorization", "Bearer $key")
                usageConn.setFixedLengthStreamingMode(payload.size)
                usageConn.outputStream.use { it.write(payload) }
                val uStatus = usageConn.responseCode
                val uStream = if (uStatus in 200..299) usageConn.inputStream else usageConn.errorStream
                val uBody = readBoundedUtf8(uStream)
                if (uStatus !in 200..299) {
                    val prev = redact(if (uBody.length > 140) uBody.take(140) + "..." else uBody, key)
                    usageError = "xAI usage query failed (HTTP $uStatus): $prev"
                } else {
                    val uObj = JSONObject(uBody)
                    val series = uObj.optJSONArray("timeSeries")
                    var total = 0.0
                    if (series != null) {
                        for (i in 0 until series.length()) {
                            val item = series.optJSONObject(i) ?: continue
                            val pts = item.optJSONArray("dataPoints") ?: continue
                            for (j in 0 until pts.length()) {
                                val pm = pts.optJSONObject(j) ?: continue
                                val vals = pm.optJSONArray("values") ?: continue
                                if (vals.length() > 0) {
                                    val v = vals.optDouble(0, Double.NaN)
                                    if (!v.isNaN() && !v.isInfinite()) total += v
                                }
                            }
                        }
                    }
                    monthSpend = total
                    hasMonthSpend = true
                }
            } catch (e: Exception) {
                usageError = redact("xAI usage query failed: ${e.message ?: "network error"}", key)
            } finally {
                try {
                    usageConn?.disconnect()
                } catch (_: Throwable) {
                }
            }
        }

        return QuotaStatus(
            ok = ok,
            fetchedAtMs = nowMs,
            teamId = cleanTeam,
            prepaidBalanceCents = cents,
            prepaidBalanceUsd = balanceUsd,
            monthSpendUsd = monthSpend,
            hasMonthSpend = hasMonthSpend,
            currency = "USD",
            periodLabel = periodLabel,
            error = error,
            usageError = usageError,
        )
    }

    @JvmStatic
    fun syncQuotaAsync(
        context: Context?,
        accountId: String?,
        force: Boolean = true,
        onResult: ((String, String?, QuotaStatus?) -> Unit)? = null,
    ) {
        val id = accountId?.trim().orEmpty()
        if (context == null || id.isEmpty()) {
            onResult?.invoke(id, "xAI account not found.", null)
            return
        }
        val appCtx = context.applicationContext ?: context
        val worker = Thread({
            val spec = AiProfileStore.extractSpecs(AiModelManager.getConfig(appCtx))
                .firstOrNull { it.id == id && "xai".equals(it.providerId, ignoreCase = true) && it.apiKey.isNotEmpty() }
            if (spec == null) {
                onResult?.invoke(id, "xAI account not found.", null)
                return@Thread
            }
            val raw = spec.rawJson ?: JSONObject()
            val teamId = raw.optClean("xaiTeamId")
            val mgmtKey = raw.optClean("xaiManagementKey")
            if (teamId.isEmpty() || mgmtKey.isEmpty()) {
                onResult?.invoke(id, "Add your xAI Team ID and Management API Key to sync balance.", null)
                return@Thread
            }
            val cached = quotaCache[id]
            if (!force && cached != null && cached.ok && System.currentTimeMillis() - cached.fetchedAtMs < 60_000L) {
                onResult?.invoke(id, cached.error.ifBlank { null }, cached)
                return@Thread
            }
            val status = fetchQuota(mgmtKey, teamId)
            if (status.ok) {
                quotaCache[id] = status
            }
            onResult?.invoke(id, status.error.ifBlank { null }, status)
        }, "XaiQuotaSync")
        worker.isDaemon = true
        worker.start()
    }

    @JvmStatic
    fun validateApiKey(
        apiKey: String,
        modelsUrl: String = DEFAULT_MODELS_URL,
    ): Pair<Boolean, String> {
        val key = apiKey.trim()
        if (key.isEmpty()) return Pair(false, "xAI API key cannot be empty.")
        val target = AiProfileStore.trimTrailingSlashes(modelsUrl.ifBlank { DEFAULT_MODELS_URL })
        var conn: HttpURLConnection? = null
        return try {
            val url = URL(target)
            if (!url.userInfo.isNullOrEmpty()) return Pair(false, "Invalid models URL")
            val isHttps = url.protocol.equals("https", ignoreCase = true)
            val isLoopback = isLoopbackHttpUrl(url)
            conn = when {
                isHttps -> (url.openConnection() as? HttpsURLConnection)
                isLoopback -> (url.openConnection() as? HttpURLConnection)
                else -> return Pair(false, "HTTPS connection required")
            }
            val c = conn ?: return Pair(false, "xAI connection unavailable")
            c.requestMethod = "GET"
            c.instanceFollowRedirects = false
            c.connectTimeout = AUTH_TIMEOUT_MS
            c.readTimeout = AUTH_TIMEOUT_MS
            c.setRequestProperty("Accept", "application/json")
            c.setRequestProperty("Authorization", "Bearer $key")
            val status = c.responseCode
            val stream = if (status in 200..299) c.inputStream else c.errorStream
            val body = readBoundedUtf8(stream)
            if (status == 401 || status == 403) {
                return Pair(false, "xAI credentials rejected (HTTP $status).")
            }
            if (status !in 200..299) {
                val preview = redact(if (body.length > 140) body.take(140) + "..." else body, key)
                return Pair(false, "xAI key validation failed (HTTP $status): $preview")
            }
            Pair(true, "")
        } catch (e: Exception) {
            Pair(false, redact(e.message ?: "Network error", key))
        } finally {
            try {
                conn?.disconnect()
            } catch (_: Throwable) {
            }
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
        if (key.isEmpty()) return Pair(null, "xAI API key cannot be empty.")
        if (validateOnline) {
            val (ok, err) = validateApiKey(key)
            if (!ok) return Pair(null, err)
        }
        val creds = Credentials(
            authMode = "api_key",
            apiKey = key,
            keyName = label?.trim().orEmpty(),
            authenticatedAt = nowIsoUtc(),
        )
        val saved = saveCredentialsAsProfile(context, creds, enableByok = true, keyNameOverride = label?.trim())
        if (!saved) {
            return Pair(null, "Failed to save xAI account to local configuration.")
        }
        return Pair(creds, null)
    }

    fun discoverOAuthEndpoints(issuer: String = DEFAULT_OAUTH_ISSUER): Pair<Endpoints?, String?> {
        val base = AiProfileStore.trimTrailingSlashes(issuer.ifBlank { DEFAULT_OAUTH_ISSUER })
        val parsedBase = try {
            URL(base)
        } catch (e: Exception) {
            return Pair(null, "Invalid xAI OAuth issuer URL: $base")
        }
        val issuerIsLoopbackHttp = isLoopbackHttpUrl(parsedBase)
        if (!parsedBase.userInfo.isNullOrEmpty() || (!parsedBase.protocol.equals("https", ignoreCase = true) && !issuerIsLoopbackHttp)) {
            return Pair(null, "xAI OAuth issuer must use HTTPS.")
        }
        var conn: HttpURLConnection? = null
        return try {
            val url = URL("$base/.well-known/openid-configuration")
            conn = url.openConnection() as? HttpURLConnection ?: return Pair(null, "Could not open OIDC discovery URL.")
            conn.requestMethod = "GET"
            conn.instanceFollowRedirects = false
            conn.connectTimeout = AUTH_TIMEOUT_MS
            conn.readTimeout = AUTH_TIMEOUT_MS
            conn.setRequestProperty("Accept", "application/json")
            val status = conn.responseCode
            if (status == 404) {
                return Pair(Endpoints(base, "$base/oauth2/authorize", "$base/oauth2/token", "$base/oauth2/userinfo"), null)
            }
            if (status !in 200..299) {
                return Pair(null, "xAI OIDC discovery returned HTTP $status.")
            }
            val body = readBoundedUtf8(conn.inputStream)
            val obj = JSONObject(body)
            val authUrl = AiProfileStore.trimTrailingSlashes(obj.optString("authorization_endpoint", ""))
            val tokenUrl = AiProfileStore.trimTrailingSlashes(obj.optString("token_endpoint", ""))
            val userinfoUrl = AiProfileStore.trimTrailingSlashes(obj.optString("userinfo_endpoint", ""))
            if (authUrl.isEmpty() || tokenUrl.isEmpty()) {
                return Pair(null, "xAI OIDC discovery missing authorization_endpoint or token_endpoint.")
            }
            fun isSafeEndpoint(rawUrl: String): Boolean {
                return try {
                    val u = URL(rawUrl)
                    if (!u.userInfo.isNullOrEmpty()) return false
                    if (u.protocol.equals("https", ignoreCase = true)) return true
                    issuerIsLoopbackHttp && isLoopbackHttpUrl(u)
                } catch (_: Throwable) {
                    false
                }
            }
            if (!isSafeEndpoint(authUrl) || !isSafeEndpoint(tokenUrl) || (userinfoUrl.isNotEmpty() && !isSafeEndpoint(userinfoUrl))) {
                return Pair(null, "xAI OIDC discovery returned unsafe non-HTTPS endpoint.")
            }
            val resolvedIssuer = obj.optString("issuer", "").trim().ifBlank { base }
            Pair(Endpoints(resolvedIssuer, authUrl, tokenUrl, userinfoUrl), null)
        } catch (e: Exception) {
            Pair(null, redact(e.message ?: "OIDC discovery network error"))
        } finally {
            try {
                conn?.disconnect()
            } catch (_: Throwable) {
            }
        }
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

    @JvmStatic
    fun beginOAuthLogin(
        activity: Activity,
        clientId: String,
        clientSecret: String? = null,
        scopes: String? = null,
        callbackPort: String? = null,
        issuer: String = DEFAULT_OAUTH_ISSUER,
        modelsUrl: String = DEFAULT_MODELS_URL,
        onComplete: (Credentials?, String?) -> Unit,
    ) {
        cancelBrowserLogin()
        val cancelled = AtomicBoolean(false)
        activeCancelled = cancelled
        browserLoginInProgress.set(true)
        val appCtx = activity.applicationContext ?: activity
        val cleanClientId = clientId.trim()
        val cleanSecret = clientSecret?.trim().orEmpty()
        val cleanScopes = scopes?.trim().orEmpty().ifBlank { DEFAULT_OAUTH_SCOPES }

        val worker = Thread({
            var server: ServerSocket? = null
            try {
                if (cleanClientId.isEmpty()) {
                    onComplete(null, "xAI OAuth Client ID is required (register an app at console.x.ai).")
                    return@Thread
                }
                val (port, portErr) = validateCallbackPort(callbackPort)
                if (portErr != null || port == null) {
                    onComplete(null, portErr ?: "Invalid OAuth callback port.")
                    return@Thread
                }
                val (ep, epErr) = discoverOAuthEndpoints(issuer)
                if (epErr != null || ep == null) {
                    onComplete(null, epErr ?: "Failed to discover xAI OAuth endpoints.")
                    return@Thread
                }
                val state = randomHexState()
                val (verifier, challenge) = generatePkcePair()

                server = ServerSocket(port, 8, InetAddress.getByName("127.0.0.1"))
                activeServer = server
                val boundPort = server.localPort
                val redirectUri = "http://127.0.0.1:$boundPort/callback"
                val loginUrl = "${ep.authorizeUrl}?response_type=code" +
                    "&client_id=${URLEncoder.encode(cleanClientId, "UTF-8")}" +
                    "&redirect_uri=${URLEncoder.encode(redirectUri, "UTF-8")}" +
                    "&scope=${URLEncoder.encode(cleanScopes, "UTF-8")}" +
                    "&state=${URLEncoder.encode(state, "UTF-8")}" +
                    "&code_challenge=${URLEncoder.encode(challenge, "UTF-8")}" +
                    "&code_challenge_method=S256"

                activity.runOnUiThread {
                    if (!cancelled.get()) {
                        val opened = CustomTabLauncher().openInBrowser(activity, loginUrl)
                        if (!opened) {
                            cancelBrowserLogin()
                            onComplete(null, "Could not open browser for xAI OAuth sign-in.")
                        }
                    }
                }

                val deadline = System.currentTimeMillis() + LOGIN_TIMEOUT_MS
                var authCode = ""
                var cbError: String? = null
                while (!cancelled.get() && authCode.isEmpty() && cbError == null) {
                    val remaining = (deadline - System.currentTimeMillis()).toInt()
                    if (remaining <= 0) {
                        cbError = "xAI OAuth sign-in timed out."
                        break
                    }
                    server.soTimeout = remaining
                    val socket = try {
                        server.accept()
                    } catch (_: Exception) {
                        if (cancelled.get()) return@Thread
                        cbError = "xAI OAuth sign-in cancelled or timed out."
                        break
                    }
                    socket.use { sock ->
                        val outcome = handleOAuthCallback(sock, state)
                        if (outcome.first != null) authCode = outcome.first ?: ""
                        else if (outcome.second != null) cbError = outcome.second
                    }
                }
                if (cancelled.get()) return@Thread
                if (cbError != null || authCode.isEmpty()) {
                    onComplete(null, cbError ?: "xAI OAuth sign-in failed.")
                    return@Thread
                }

                val tokenResult = exchangeCode(ep, cleanClientId, cleanSecret, authCode, redirectUri, verifier)
                if (!tokenResult.first) {
                    onComplete(null, tokenResult.second)
                    return@Thread
                }
                val (accessToken, refreshToken, expiresAt) = tokenResult.third!!
                var userId = ""
                var userName = ""
                var email = ""
                if (ep.userinfoUrl.isNotEmpty()) {
                    fetchUserinfo(ep.userinfoUrl, accessToken)?.let { info ->
                        userId = info.first
                        userName = info.second
                        email = info.third
                    }
                }
                val (valOk, valErr) = validateApiKey(accessToken, modelsUrl)
                if (!valOk) {
                    onComplete(null, valErr)
                    return@Thread
                }
                val creds = Credentials(
                    authMode = "oauth",
                    apiKey = accessToken,
                    refreshToken = refreshToken,
                    tokenExpiresAt = expiresAt,
                    oauthClientId = cleanClientId,
                    oauthClientSecret = cleanSecret,
                    oauthIssuer = ep.issuer,
                    oauthAuthorizeUrl = ep.authorizeUrl,
                    oauthTokenUrl = ep.tokenUrl,
                    oauthUserinfoUrl = ep.userinfoUrl,
                    oauthScopes = cleanScopes,
                    email = email,
                    userId = userId,
                    userName = userName,
                    authenticatedAt = nowIsoUtc(),
                )
                val saved = saveCredentialsAsProfile(appCtx, creds, enableByok = true)
                if (!saved) {
                    onComplete(null, "Failed to save xAI OAuth account to local configuration.")
                    return@Thread
                }
                onComplete(creds, null)
            } catch (e: Exception) {
                if (!cancelled.get()) {
                    onComplete(null, redact(e.message ?: "xAI OAuth sign-in failed.", cleanSecret, cleanClientId))
                }
            } finally {
                try {
                    server?.close()
                } catch (_: Throwable) {
                }
                if (activeServer === server) activeServer = null
                browserLoginInProgress.set(false)
            }
        }, "XaiOAuthLoginLoopback")
        worker.isDaemon = true
        worker.start()
    }

    private fun handleOAuthCallback(socket: Socket, expectedState: String): Pair<String?, String?> {
        return try {
            socket.soTimeout = 10_000
            val input = socket.getInputStream()
            val headerBuf = StringBuilder()
            var b = input.read()
            while (b >= 0 && headerBuf.length < 16 * 1024) {
                headerBuf.append(b.toChar())
                if (headerBuf.endsWith("\r\n\r\n")) break
                b = input.read()
            }
            val lines = headerBuf.toString().split("\r\n")
            val reqParts = lines.firstOrNull()?.split(" ") ?: return Pair(null, null)
            if (reqParts.size < 2) return Pair(null, null)
            val method = reqParts[0].uppercase(Locale.US)
            val path = reqParts[1]
            val urlObj = URL("http://127.0.0.1$path")
            if (method != "GET") {
                writeHttp(socket, 405, "text/html; charset=utf-8", callbackHtml("Return to Paragrav", "Use browser redirect to complete xAI sign-in.", false))
                return Pair(null, null)
            }
            if (urlObj.path != "/callback") {
                writeHttp(socket, 404, "text/html; charset=utf-8", callbackHtml("Not found", "This endpoint completes xAI sign-in automatically.", false))
                return Pair(null, null)
            }
            val query = urlObj.query.orEmpty()
            val fields = HashMap<String, String>()
            for (pair in query.split("&")) {
                val eq = pair.indexOf('=')
                if (eq > 0) {
                    fields[URLDecoder.decode(pair.substring(0, eq), "UTF-8")] =
                        URLDecoder.decode(pair.substring(eq + 1), "UTF-8")
                }
            }
            val cbState = fields["state"].orEmpty()
            if (!MessageDigest.isEqual(cbState.toByteArray(StandardCharsets.UTF_8), expectedState.toByteArray(StandardCharsets.UTF_8))) {
                writeHttp(socket, 403, "text/html; charset=utf-8", callbackHtml("Invalid state token", "Restart sign-in from Paragrav.", false))
                return Pair(null, null)
            }
            val err = fields["error"].orEmpty().trim()
            if (err.isNotEmpty()) {
                val msg = fields["error_description"].orEmpty().trim().ifBlank { err }
                writeHttp(socket, 200, "text/html; charset=utf-8", callbackHtml("Sign-in cancelled", msg, false))
                return Pair(null, msg)
            }
            val code = fields["code"].orEmpty().trim()
            if (code.isEmpty()) {
                writeHttp(socket, 400, "text/html; charset=utf-8", callbackHtml("Missing authorization code", "Required parameters are missing.", false))
                return Pair(null, null)
            }
            writeHttp(socket, 200, "text/html; charset=utf-8", callbackHtml("Signed in to xAI", "Authorization complete. You can return to Paragrav now.", true))
            Pair(code, null)
        } catch (e: Exception) {
            Pair(null, null)
        }
    }

    private fun exchangeCode(
        ep: Endpoints,
        clientId: String,
        clientSecret: String,
        code: String,
        redirectUri: String,
        verifier: String,
    ): Triple<Boolean, String, Triple<String, String, String>?> {
        var conn: HttpURLConnection? = null
        return try {
            val form = buildString {
                append("grant_type=authorization_code")
                append("&code=").append(URLEncoder.encode(code, "UTF-8"))
                append("&redirect_uri=").append(URLEncoder.encode(redirectUri, "UTF-8"))
                append("&client_id=").append(URLEncoder.encode(clientId, "UTF-8"))
                append("&code_verifier=").append(URLEncoder.encode(verifier, "UTF-8"))
                if (clientSecret.isNotEmpty()) {
                    append("&client_secret=").append(URLEncoder.encode(clientSecret, "UTF-8"))
                }
            }.toByteArray(StandardCharsets.UTF_8)
            conn = (URL(ep.tokenUrl).openConnection() as HttpURLConnection).apply {
                requestMethod = "POST"
                instanceFollowRedirects = false
                doOutput = true
                connectTimeout = AUTH_TIMEOUT_MS
                readTimeout = AUTH_TIMEOUT_MS
                setRequestProperty("Content-Type", "application/x-www-form-urlencoded")
                setRequestProperty("Accept", "application/json")
                setFixedLengthStreamingMode(form.size)
            }
            conn.outputStream.use { it.write(form) }
            val status = conn.responseCode
            val stream = if (status in 200..299) conn.inputStream else conn.errorStream
            val body = readBoundedUtf8(stream)
            if (status !in 200..299) {
                val preview = redact(if (body.length > 140) body.take(140) + "..." else body, clientSecret, verifier, code)
                return Triple(false, "xAI token exchange failed (HTTP $status): $preview", null)
            }
            val obj = JSONObject(body)
            val access = obj.optString("access_token", "").trim()
            if (access.isEmpty()) return Triple(false, "xAI token response missing access_token.", null)
            val refresh = obj.optString("refresh_token", "").trim()
            val expiresIn = obj.optLong("expires_in", 0L)
            val expiresAt = if (expiresIn > 0L) {
                isoFromEpochSeconds(System.currentTimeMillis() / 1000L + expiresIn)
            } else ""
            Triple(true, "", Triple(access, refresh, expiresAt))
        } catch (e: Exception) {
            Triple(false, redact(e.message ?: "xAI token exchange network error.", clientSecret, verifier, code), null)
        } finally {
            try {
                conn?.disconnect()
            } catch (_: Throwable) {
            }
        }
    }

    private fun fetchUserinfo(userinfoUrl: String, accessToken: String): Triple<String, String, String>? {
        var conn: HttpURLConnection? = null
        return try {
            conn = (URL(userinfoUrl).openConnection() as HttpURLConnection).apply {
                requestMethod = "GET"
                instanceFollowRedirects = false
                connectTimeout = AUTH_TIMEOUT_MS
                readTimeout = AUTH_TIMEOUT_MS
                setRequestProperty("Accept", "application/json")
                setRequestProperty("Authorization", "Bearer $accessToken")
            }
            if (conn.responseCode !in 200..299) return null
            val body = readBoundedUtf8(conn.inputStream)
            val obj = JSONObject(body)
            val uid = obj.optString("sub", "").trim().ifBlank { obj.optString("user_id", obj.optString("id", "")).trim() }
            val uname = obj.optString("preferred_username", "").trim().ifBlank { obj.optString("name", obj.optString("username", "")).trim() }
            val email = obj.optString("email", "").trim()
            Triple(uid, uname, email)
        } catch (_: Throwable) {
            null
        } finally {
            try {
                conn?.disconnect()
            } catch (_: Throwable) {
            }
        }
    }

    private fun parseEpochMs(raw: String): Long {
        val s = raw.trim()
        if (s.isEmpty()) return 0L
        s.toLongOrNull()?.let { if (it > 0L) return if (it < 10_000_000_000L) it * 1000L else it }
        return try {
            val fmt = SimpleDateFormat("yyyy-MM-dd'T'HH:mm:ss'Z'", Locale.US).apply {
                timeZone = TimeZone.getTimeZone("UTC")
            }
            fmt.parse(s.substringBefore('.'))?.time ?: 0L
        } catch (_: Throwable) {
            0L
        }
    }

    @JvmStatic
    fun ensureFreshAccessToken(context: Context?, spec: AiProfileStore.ProfileSpec?): Pair<String, String?> {
        if (spec == null) return Pair("", "xAI profile is null.")
        if (!"xai".equals(spec.providerId, ignoreCase = true)) return Pair(spec.apiKey, null)
        val raw = spec.rawJson ?: return Pair(spec.apiKey, null)
        val authMode = raw.optClean("xaiAuthMode").lowercase(Locale.US)
        val refreshToken = raw.optClean("xaiRefreshToken")
        val expiresMs = parseEpochMs(raw.optClean("xaiTokenExpiresAt"))
        if (authMode != "oauth" || refreshToken.isEmpty() || expiresMs <= 0L) {
            return Pair(spec.apiKey, null)
        }
        if (System.currentTimeMillis() + REFRESH_SKEW_MS < expiresMs) {
            return Pair(spec.apiKey, null)
        }
        val lockKey = spec.id.ifBlank { spec.apiKey.take(12) }
        val lock = refreshLocks.computeIfAbsent(lockKey) { Any() }
        synchronized(lock) {
            if (context == null) return Pair("", "Context required for xAI token refresh.")
            val freshCfg = AiModelManager.getConfig(context)
            val freshSpec = AiProfileStore.extractSpecs(freshCfg).firstOrNull { it.id == spec.id }
            if (freshSpec == null) return Pair(spec.apiKey, null)
            val freshRaw = freshSpec.rawJson ?: JSONObject()
            val freshExp = parseEpochMs(freshRaw.optClean("xaiTokenExpiresAt"))
            if (freshExp > 0L && System.currentTimeMillis() + REFRESH_SKEW_MS < freshExp) {
                return Pair(freshSpec.apiKey, null)
            }
            val clientId = freshRaw.optClean("xaiOAuthClientId")
            val clientSecret = freshRaw.optClean("xaiOAuthClientSecret")
            val tokenUrl = freshRaw.optClean("xaiOAuthTokenUrl").ifBlank {
                freshRaw.optClean("xaiOAuthIssuer").ifBlank { DEFAULT_OAUTH_ISSUER }.trimEnd('/') + "/oauth2/token"
            }
            val freshRefresh = freshRaw.optClean("xaiRefreshToken").ifBlank { refreshToken }
            if (clientId.isEmpty() || freshRefresh.isEmpty()) {
                return Pair("", "xAI OAuth profile is missing refresh credentials; sign in again.")
            }
            var conn: HttpURLConnection? = null
            try {
                val form = buildString {
                    append("grant_type=refresh_token")
                    append("&refresh_token=").append(URLEncoder.encode(freshRefresh, "UTF-8"))
                    append("&client_id=").append(URLEncoder.encode(clientId, "UTF-8"))
                    if (clientSecret.isNotEmpty()) {
                        append("&client_secret=").append(URLEncoder.encode(clientSecret, "UTF-8"))
                    }
                }.toByteArray(StandardCharsets.UTF_8)
                conn = (URL(tokenUrl).openConnection() as HttpURLConnection).apply {
                    requestMethod = "POST"
                    instanceFollowRedirects = false
                    doOutput = true
                    connectTimeout = AUTH_TIMEOUT_MS
                    readTimeout = AUTH_TIMEOUT_MS
                    setRequestProperty("Content-Type", "application/x-www-form-urlencoded")
                    setRequestProperty("Accept", "application/json")
                    setFixedLengthStreamingMode(form.size)
                }
                conn.outputStream.use { it.write(form) }
                val status = conn.responseCode
                val stream = if (status in 200..299) conn.inputStream else conn.errorStream
                val body = readBoundedUtf8(stream)
                if (status !in 200..299) {
                    val preview = redact(if (body.length > 140) body.take(140) + "..." else body, freshRefresh, clientSecret)
                    return Pair("", "xAI OAuth token refresh failed (HTTP $status): $preview")
                }
                val obj = JSONObject(body)
                val newAccess = obj.optString("access_token", "").trim()
                if (newAccess.isEmpty()) return Pair("", "xAI token refresh response missing access_token.")
                val newRefresh = obj.optString("refresh_token", "").trim().ifBlank { freshRefresh }
                val expiresIn = obj.optLong("expires_in", 0L)
                val newExpires = if (expiresIn > 0L) isoFromEpochSeconds(System.currentTimeMillis() / 1000L + expiresIn) else ""
                AiModelManager.updateConfigLocked(context) { cfg ->
                    val profiles = cfg.optJSONArray("profiles")
                    if (profiles != null) {
                        for (i in 0 until profiles.length()) {
                            val p = profiles.optJSONObject(i) ?: continue
                            if (p.optString("id", "") == spec.id) {
                                p.put("apiKey", newAccess)
                                p.put("xaiRefreshToken", newRefresh)
                                if (newExpires.isNotEmpty()) p.put("xaiTokenExpiresAt", newExpires)
                                break
                            }
                        }
                    }
                    cfg
                }
                return Pair(newAccess, null)
            } catch (e: Exception) {
                return Pair("", redact(e.message ?: "xAI token refresh network error.", freshRefresh, clientSecret))
            } finally {
                try {
                    conn?.disconnect()
                } catch (_: Throwable) {
                }
            }
        }
    }

    @JvmStatic
    fun openConsoleLogin(activity: Activity, onOpened: (Boolean) -> Unit = {}) {
        val opened = try {
            CustomTabLauncher().openInBrowser(activity, DEFAULT_CONSOLE_URL)
        } catch (_: Throwable) {
            false
        }
        onOpened(opened)
    }

    private fun writeHttp(socket: Socket, status: Int, contentType: String, body: String) {
        val bytes = body.toByteArray(StandardCharsets.UTF_8)
        val reason = when (status) {
            200 -> "OK"
            400 -> "Bad Request"
            403 -> "Forbidden"
            405 -> "Method Not Allowed"
            else -> "Error"
        }
        val header = "HTTP/1.1 $status $reason\r\n" +
            "Content-Type: $contentType\r\n" +
            "Content-Length: ${bytes.size}\r\n" +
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
            "</style></head><body><div class=\"card\"><span class=\"dot\"></span>" +
            "<h1 style=\"font-size:20px;margin:0 0 8px\">${esc(title)}</h1><p style=\"font-size:14px;color:#a1a1aa;margin:0;line-height:1.5\">${esc(msg)}</p></div></body></html>"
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

    private fun randomHexState(): String {
        val bytes = ByteArray(16)
        SecureRandom().nextBytes(bytes)
        return bytes.joinToString("") { String.format(Locale.US, "%02x", it) }
    }

    private fun nowIsoUtc(): String = isoFromEpochSeconds(System.currentTimeMillis() / 1000L)

    private fun isoFromEpochSeconds(sec: Long): String {
        val fmt = SimpleDateFormat("yyyy-MM-dd'T'HH:mm:ss'Z'", Locale.US)
        fmt.timeZone = TimeZone.getTimeZone("UTC")
        return fmt.format(Date(sec * 1000L))
    }

    fun buildDefaultModelsArray(): JSONArray {
        val arr = JSONArray()
        fun add(
            id: String, name: String, thinking: Boolean, ctx: Int, outTok: Int,
            efforts: List<String> = emptyList(), defaultEffort: String = ""
        ) {
            val obj = JSONObject()
                .put("modelId", id)
                .put("displayName", name)
                .put("supportsThinking", thinking)
                .put("enabled", true)
                .put("maxTokens", ctx)
                .put("maxOutputTokens", outTok)
            if (efforts.isNotEmpty()) {
                val ea = JSONArray()
                for (e in efforts) ea.put(e)
                obj.put("supportedEfforts", ea)
                if (defaultEffort.isNotEmpty()) obj.put("defaultEffort", defaultEffort)
            }
            arr.put(obj)
        }
        add("grok-4.7", "Grok 4.7", true, 500000, 65536, listOf("low", "medium", "high", "xhigh"), "high")
        add("grok-4.20-0309-reasoning", "Grok 4.20 Reasoning", true, 256000, 65536, listOf("low", "medium", "high", "xhigh"), "high")
        add("grok-4.20-0309-non-reasoning", "Grok 4.20 Non-Reasoning", false, 256000, 65536)
        add("grok-3-beta", "Grok 3", false, 131072, 16384)
        add("grok-3-mini-beta", "Grok 3 Mini (Reasoning)", true, 131072, 16384, listOf("low", "medium", "high"), "medium")
        return arr
    }
}

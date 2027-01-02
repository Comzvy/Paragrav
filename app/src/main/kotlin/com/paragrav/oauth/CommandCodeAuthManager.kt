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
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicReference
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
    const val CREDITS_PATH = "/alpha/billing/credits"
    const val SUBSCRIPTIONS_PATH = "/alpha/billing/subscriptions"
    const val USAGE_SUMMARY_PATH = "/alpha/usage/summary"
    private const val MAX_CALLBACK_BYTES = 64 * 1024
    private const val LOGIN_TIMEOUT_MS = 3 * 60 * 1000L

    data class Credentials(
        val apiKey: String,
        val userId: String = "",
        val userName: String = "",
        val keyName: String = "",
        val authenticatedAt: String = "",
        val planId: String = "",
        val orgId: String = "",
    )

    data class ValidationResult(
        val ok: Boolean,
        val userId: String = "",
        val userName: String = "",
        val email: String = "",
        val planId: String = "",
        val error: String = "",
    )

    data class Account(
        val id: String,
        val name: String,
        val email: String = "",
        val userId: String = "",
        val keyName: String = "",
        val authenticatedAt: String = "",
        val planId: String = "",
        val active: Boolean = false,
        val enabled: Boolean = true,
        val priority: Int = 0,
    )

    data class WindowLimit(
        val used: Double = 0.0,
        val cap: Double = 0.0,
        val remainingPercent: Int = -1,
        val exceeded: Boolean = false,
        val resetAtMs: Long = 0L,
        val resetRemainingMs: Long = 0L,
        val usedPercent: Int = -1,
    ) {
        fun toJson(): JSONObject = JSONObject()
            .put("used", used)
            .put("cap", cap)
            .put("usedPercent", usedPercent)
            .put("remainingPercent", remainingPercent)
            .put("exceeded", exceeded)
            .put("resetAtMs", resetAtMs)
            .put("resetRemainingMs", resetRemainingMs)
    }

    data class QuotaStatus(
        val ok: Boolean = false,
        val fetchedAtMs: Long = 0L,
        val planId: String = "",
        val subscriptionStatus: String = "",
        val periodEnd: String = "",
        val monthlyCredits: Double = 0.0,
        val purchasedCredits: Double = 0.0,
        val freeCredits: Double = 0.0,
        val totalMonthlyCredits: Double = 0.0,
        val belowThreshold: Boolean = false,
        val limited: Boolean = false,
        val fiveHour: WindowLimit? = null,
        val weekly: WindowLimit? = null,
        val monthly: WindowLimit? = null,
        val error: String = "",
    ) {
        fun toJson(): JSONObject {
            val obj = JSONObject()
                .put("ok", ok)
                .put("fetchedAtMs", fetchedAtMs)
                .put("monthlyCredits", monthlyCredits)
                .put("purchasedCredits", purchasedCredits)
                .put("freeCredits", freeCredits)
                .put("totalMonthlyCredits", totalMonthlyCredits)
                .put("belowThreshold", belowThreshold)
                .put("limited", limited)
            if (planId.isNotEmpty()) obj.put("planId", planId)
            if (subscriptionStatus.isNotEmpty()) obj.put("subscriptionStatus", subscriptionStatus)
            if (periodEnd.isNotEmpty()) obj.put("periodEnd", periodEnd)
            if (fiveHour != null) obj.put("fiveHour", fiveHour.toJson()) else obj.put("fiveHour", JSONObject.NULL)
            if (weekly != null) obj.put("weekly", weekly.toJson()) else obj.put("weekly", JSONObject.NULL)
            if (monthly != null) obj.put("monthly", monthly.toJson()) else obj.put("monthly", JSONObject.NULL)
            if (error.isNotEmpty()) obj.put("error", error)
            return obj
        }
    }

    private val quotaCache = ConcurrentHashMap<String, QuotaStatus>()

    @Volatile
    private var activeServer: ServerSocket? = null

    @Volatile
    private var activeCancelled = AtomicBoolean(false)

    @Volatile
    private var browserLoginInProgress: AtomicBoolean = AtomicBoolean(false)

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

    private fun JSONObject.optCleanString(key: String): String {
        if (isNull(key)) return ""
        val v = optString(key, "").trim()
        return if (v.equals("null", ignoreCase = true)) "" else v
    }

    private fun cleanStringOrEmpty(raw: String?): String {
        val v = raw?.trim().orEmpty()
        return if (v.equals("null", ignoreCase = true)) "" else v
    }

    @JvmStatic
    fun readLocalAuthFile(context: Context?): Credentials? {
        val file = findLocalAuthFile(context) ?: return null
        return try {
            val json = JSONObject(file.readText(StandardCharsets.UTF_8))
            val key = json.optCleanString("apiKey")
            if (key.isEmpty()) return null
            Credentials(
                apiKey = key,
                userId = json.optCleanString("userId"),
                userName = json.optCleanString("userName"),
                keyName = json.optCleanString("keyName"),
                authenticatedAt = json.optCleanString("authenticatedAt"),
            )
        } catch (e: Exception) {
            Log.w(TAG, "Failed to read CommandCode auth.json: ${e.message}")
            null
        }
    }

    /** Returns the currently active CommandCode profile (or first connected profile). */
    @JvmStatic
    fun getConnectedProfile(context: Context?): AiProfileStore.ProfileSpec? {
        if (context == null) return null
        val cfg = AiModelManager.getConfig(context)
        val specs = AiProfileStore.extractSpecs(cfg).filter {
            "commandcode".equals(it.providerId, ignoreCase = true) && it.apiKey.isNotEmpty()
        }
        if (specs.isEmpty()) return null
        val activeId = cfg.optString("activeProfileId", "")
        return specs.firstOrNull { it.id == activeId } ?: specs.first()
    }

    /** Returns all saved CommandCode accounts, ordered by priority. */
    @JvmStatic
    fun getSavedAccounts(context: Context?): List<Account> {
        if (context == null) return emptyList()
        val cfg = AiModelManager.getConfig(context)
        val activeId = cfg.optString("activeProfileId", "")
        val activeProvider = cfg.optString("activeProvider", "")
        val hybridActive = !"commandcode".equals(activeProvider, ignoreCase = true) ||
            activeId.isEmpty()
        val out = ArrayList<Account>()
        for (spec in AiProfileStore.extractSpecs(cfg)) {
            if (!"commandcode".equals(spec.providerId, ignoreCase = true) || spec.apiKey.isEmpty()) continue
            val raw = spec.rawJson ?: JSONObject()
            val userId = raw.optCleanString("commandCodeUserId").ifBlank { raw.optCleanString("userId") }
            val email = raw.optCleanString("commandCodeEmail").ifBlank { raw.optCleanString("email") }
            val keyName = raw.optCleanString("commandCodeKeyName")
            val authAt = raw.optCleanString("commandCodeAuthenticatedAt")
            val planId = raw.optCleanString("commandCodePlanId")
            out.add(
                Account(
                    id = spec.id,
                    name = spec.name.ifBlank { "CommandCode Account" },
                    email = email,
                    userId = userId,
                    keyName = keyName,
                    authenticatedAt = authAt,
                    planId = planId,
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
                val item = JSONObject()
                    .put("id", a.id)
                    .put("name", a.name)
                    .put("email", a.email)
                    .put("userId", a.userId)
                    .put("keyName", a.keyName)
                    .put("authenticatedAt", a.authenticatedAt)
                    .put("planId", a.planId)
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
                root.put("error", e.message ?: "Failed to load CommandCode accounts")
            } catch (_: Exception) {
            }
        }
        return root.toString()
    }

    private fun ensureCommandCodeModels(cfg: JSONObject): JSONArray {
        return cfg.optJSONObject("providers")
            ?.optJSONObject("commandcode")
            ?.optJSONArray("models")
            ?: buildDefaultModelsArray()
    }

    private fun normalizeCommandCodeEmail(rawEmail: String?, userName: String?, userId: String?, apiKey: String): String {
        val email = cleanStringOrEmpty(rawEmail)
        if (email.isNotEmpty()) return email
        val name = cleanStringOrEmpty(userName)
        if (name.contains("@")) return name
        val snapshot = if (apiKey.isNotBlank()) {
            val bytes = MessageDigest.getInstance("SHA-256")
                .digest(apiKey.trim().toByteArray(StandardCharsets.UTF_8))
            bytes.take(6).joinToString("") { String.format(Locale.US, "%02x", it) }
        } else {
            cleanStringOrEmpty(userId).ifEmpty { "account" }
        }
        return "cc-$snapshot"
    }

    private fun findMatchingCommandCodeProfile(
        profiles: JSONArray,
        creds: Credentials,
        email: String,
        userId: String,
    ): JSONObject? {
        val apiKey = cleanStringOrEmpty(creds.apiKey)
        val cleanEmail = cleanStringOrEmpty(email)
        val cleanUserId = cleanStringOrEmpty(userId)

        // Pass 1: exact API key match updates in place and backfills legacy metadata.
        if (apiKey.isNotEmpty()) {
            for (i in 0 until profiles.length()) {
                val p = profiles.optJSONObject(i) ?: continue
                if (!"commandcode".equals(p.optString("providerId", ""), ignoreCase = true)) continue
                if (p.optCleanString("apiKey") == apiKey) return p
            }
        }

        // Pass 2: identity match on saved metadata; never overwrite unmatched legacy profiles.
        for (i in 0 until profiles.length()) {
            val p = profiles.optJSONObject(i) ?: continue
            if (!"commandcode".equals(p.optString("providerId", ""), ignoreCase = true)) continue
            val pUser = p.optCleanString("commandCodeUserId")
            val pEmail = p.optCleanString("commandCodeEmail")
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
        planIdOverride: String? = null,
    ): JSONObject {
        val cleanApiKey = cleanStringOrEmpty(creds.apiKey)
        val cleanCredUserName = cleanStringOrEmpty(creds.userName)
        val cleanCredUserId = cleanStringOrEmpty(creds.userId)
        val cleanCredKeyName = cleanStringOrEmpty(creds.keyName)
        val cleanCredAuthAt = cleanStringOrEmpty(creds.authenticatedAt)
        val cleanCredPlanId = cleanStringOrEmpty(creds.planId)
        val resolvedPlanId = cleanStringOrEmpty(planIdOverride).ifBlank { cleanCredPlanId }

        val resolvedUserId = cleanStringOrEmpty(userIdOverride).ifBlank { cleanCredUserId }
        val resolvedEmail = cleanStringOrEmpty(emailOverride).ifBlank { cleanCredUserName }
        val identityKey = normalizeCommandCodeEmail(resolvedEmail, cleanCredUserName, resolvedUserId, cleanApiKey)
        val resolvedUserName = cleanCredUserName.ifBlank {
            if (identityKey.isNotEmpty() && !identityKey.startsWith("cc-")) identityKey else ""
        }
        val displayName = if (resolvedUserName.isNotBlank()) {
            "CommandCode ($resolvedUserName)"
        } else if (identityKey.isNotBlank() && !identityKey.startsWith("cc-")) {
            "CommandCode ($identityKey)"
        } else {
            "CommandCode Account"
        }
        val resolvedKeyName = cleanStringOrEmpty(keyNameOverride).ifBlank { cleanCredKeyName }
        val authAt = cleanCredAuthAt.ifBlank { nowIsoUtc() }

        val profiles = cfg.optJSONArray("profiles") ?: JSONArray().also { cfg.put("profiles", it) }
        val defaultModels = ensureCommandCodeModels(cfg)
        val matched = findMatchingCommandCodeProfile(profiles, creds, identityKey, resolvedUserId)
        val target: JSONObject
        if (matched != null) {
            target = matched
        } else {
            val profileId = "prof_commandcode_" + Integer.toHexString(identityKey.hashCode())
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
        target.put("providerId", "commandcode")
        target.put("apiKey", cleanApiKey)
        target.put("baseUrl", DEFAULT_API_BASE_URL)
        target.put("wireProtocol", "commandcode")
        target.put("enabled", true)
        if ((target.optJSONArray("models")?.length() ?: 0) == 0) {
            target.put("models", JSONArray(defaultModels.toString()))
        }
        target.put("commandCodeEmail", identityKey)
        if (resolvedUserId.isNotEmpty()) target.put("commandCodeUserId", resolvedUserId)
        if (resolvedUserName.isNotEmpty()) target.put("commandCodeUserName", resolvedUserName)
        if (resolvedKeyName.isNotEmpty()) target.put("commandCodeKeyName", resolvedKeyName)
        target.put("commandCodeAuthenticatedAt", authAt)
        if (resolvedPlanId.isNotEmpty()) target.put("commandCodePlanId", resolvedPlanId)
        for (i in 0 until profiles.length()) {
            profiles.optJSONObject(i)?.put("priority", i)
        }
        cfg.put("activeProfileId", target.optString("id", ""))
        cfg.put("activeProvider", "commandcode")
        if (enableByok) cfg.put("enabled", true)
        return cfg
    }

    /** Saves or updates a CommandCode account profile and makes it active. */
    @JvmStatic
    fun saveCredentialsAsProfile(
        context: Context,
        creds: Credentials,
        enableByok: Boolean = true,
        emailOverride: String? = null,
        userIdOverride: String? = null,
        keyNameOverride: String? = null,
        planIdOverride: String? = null,
    ): Boolean {
        return AiModelManager.updateConfigLocked(context) { cfg ->
            upsertCredentialsInConfig(
                cfg = cfg,
                creds = creds,
                enableByok = enableByok,
                emailOverride = emailOverride,
                userIdOverride = userIdOverride,
                keyNameOverride = keyNameOverride,
                planIdOverride = planIdOverride,
            )
        }
    }

    /** Persists a CommandCode config mutation and refreshes the running core cleanly. */
    @JvmStatic
    fun applyCommandCodeConfigChange(context: Context?): Boolean {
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
                !"commandcode".equals(target.optString("providerId", ""), ignoreCase = true) ||
                target.optString("apiKey", "").trim().isEmpty()
            ) {
                return@updateConfigLocked cfg
            }
            target.put("enabled", true)
            cfg.put("activeProfileId", id)
            cfg.put("activeProvider", "commandcode")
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
                val isCommandCode = "commandcode".equals(p.optString("providerId", ""), ignoreCase = true)
                if (isCommandCode && pId == id) {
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
        }.also { removed ->
            if (removed) clearQuotaCache(id)
        }
    }

    /** Disconnects CommandCode accounts (all, or a single account when accountId is provided). */
    @JvmStatic
    fun disconnect(context: Context, accountId: String? = null): Boolean {
        val targetId = accountId?.trim().orEmpty()
        if (targetId.isNotEmpty()) {
            return removeAccount(context, targetId)
        }
        val ok = AiModelManager.updateConfigLocked(context) { cfg ->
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
                cfg.put("activeProfileId", kept.optJSONObject(0)?.optString("id", "").orEmpty())
            }
            cfg
        }
        if (ok) clearQuotaCache(null)
        return ok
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
            val userId = userObj?.optCleanString("id").orEmpty().ifBlank { obj.optCleanString("userId").ifBlank { obj.optCleanString("id") } }
            val userName = userObj?.optCleanString("name").orEmpty()
                .ifBlank { userObj?.optCleanString("userName").orEmpty() }
                .ifBlank { obj.optCleanString("userName").ifBlank { obj.optCleanString("name") } }
            val email = userObj?.optCleanString("email").orEmpty().ifBlank { obj.optCleanString("email") }
            val planId = orgObj?.optCleanString("planId").orEmpty().ifBlank { orgObj?.optCleanString("plan").orEmpty() }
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
                planId = creds.planId.ifBlank { res.planId },
                authenticatedAt = creds.authenticatedAt.ifBlank { nowIsoUtc() },
            )
            saveCredentialsAsProfile(
                context,
                enriched,
                enableByok = true,
                emailOverride = res.email,
                userIdOverride = res.userId,
                keyNameOverride = enriched.keyName,
                planIdOverride = res.planId,
            )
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
        browserLoginInProgress.set(true)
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
                        planId = resultCreds.planId.ifBlank { validated.planId },
                    )
                    saveCredentialsAsProfile(
                        appCtx,
                        finalCreds,
                        enableByok = true,
                        emailOverride = validated.email,
                        userIdOverride = validated.userId,
                        keyNameOverride = resultCreds.keyName,
                        planIdOverride = validated.planId,
                    )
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
                browserLoginInProgress.set(false)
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
                    fields[k] = obj.optCleanString(k)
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

            val errCode = cleanStringOrEmpty(fields["error"])
            if (errCode.isNotEmpty()) {
                val msg = cleanStringOrEmpty(fields["error_description"]).ifBlank { errCode }
                if (isForm) {
                    writeHttp(socket, 200, "text/html; charset=utf-8", callbackHtml("Sign-in cancelled", msg, false), corsOrigin)
                } else {
                    writeHttp(socket, 200, "application/json", """{"success":true}""", corsOrigin)
                }
                return Pair(null, msg)
            }

            val apiKey = cleanStringOrEmpty(fields["apiKey"])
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
                userId = cleanStringOrEmpty(fields["userId"]),
                userName = cleanStringOrEmpty(fields["userName"]),
                keyName = cleanStringOrEmpty(fields["keyName"]),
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

    private fun parseJsonDouble(v: Any?): Double? {
        if (v == null || v == JSONObject.NULL) return null
        return when (v) {
            is Number -> v.toDouble()
            is String -> v.trim().toDoubleOrNull()
            else -> null
        }
    }

    @JvmStatic
    fun parseResetTimestampMs(raw: Any?, nowMs: Long): Long {
        if (raw == null || raw == JSONObject.NULL) return 0L
        if (raw is Number) {
            val f = raw.toDouble()
            if (f.isNaN() || f.isInfinite() || f <= 0.0) return 0L
            val ms = if (f >= 1e12) f.toLong() else (f * 1000.0).toLong()
            return if (ms > nowMs) ms else 0L
        }
        val s = raw.toString().trim()
        if (s.isEmpty() || s == "0" || s.equals("null", ignoreCase = true)) return 0L
        s.toDoubleOrNull()?.let { f ->
            if (!f.isNaN() && !f.isInfinite() && f > 0.0) {
                val ms = if (f >= 1e12) f.toLong() else (f * 1000.0).toLong()
                return if (ms > nowMs) ms else 0L
            }
        }
        val noFrac = s.replace(Regex("\\.\\d+(?=(?:[Zz]|[+-]\\d{2}:?\\d{2})?$)"), "").trim()
        val offsetMatch = Regex("^(\\d{4}-\\d{2}-\\d{2}[T ]\\d{2}:\\d{2}(?::\\d{2})?)([+-]\\d{2}):?(\\d{2})$").matchEntire(noFrac)
        if (offsetMatch != null) {
            val base = offsetMatch.groupValues[1].replace(' ', 'T')
            val offset = "${offsetMatch.groupValues[2]}${offsetMatch.groupValues[3]}"
            val hasSeconds = base.length >= 19
            val pattern = if (hasSeconds) "yyyy-MM-dd'T'HH:mm:ssZ" else "yyyy-MM-dd'T'HH:mmZ"
            try {
                val fmt = SimpleDateFormat(pattern, Locale.US)
                val parsed = fmt.parse("$base$offset")
                if (parsed != null) {
                    val ms = parsed.time
                    return if (ms > nowMs) ms else 0L
                }
            } catch (_: Throwable) {
            }
            return 0L
        }
        val utcCandidate = when {
            noFrac.endsWith("Z", ignoreCase = true) -> noFrac.dropLast(1).trim()
            Regex("[+-]\\d{2}:?\\d{2}$").containsMatchIn(noFrac) -> return 0L
            else -> noFrac
        }
        for (pattern in arrayOf(
            "yyyy-MM-dd'T'HH:mm:ss",
            "yyyy-MM-dd HH:mm:ss",
            "yyyy-MM-dd'T'HH:mm",
            "yyyy-MM-dd HH:mm",
        )) {
            try {
                val fmt = SimpleDateFormat(pattern, Locale.US).apply {
                    timeZone = TimeZone.getTimeZone("UTC")
                }
                val parsed = fmt.parse(utcCandidate)
                if (parsed != null) {
                    val ms = parsed.time
                    return if (ms > nowMs) ms else 0L
                }
            } catch (_: Throwable) {
            }
        }
        return 0L
    }

    @JvmStatic
    fun buildWindowLimit(
        used: Double,
        cap: Double,
        exceeded: Boolean,
        resetAtMs: Long,
        nowMs: Long,
    ): WindowLimit {
        var usedPct = -1
        var remPct = -1
        if (exceeded) {
            usedPct = 100
            remPct = 0
        } else if (cap > 0.0) {
            usedPct = kotlin.math.round((used / cap) * 100.0).toInt().coerceIn(0, 100)
            remPct = 100 - usedPct
        }
        val remainingMs = if (resetAtMs > nowMs) resetAtMs - nowMs else 0L
        return WindowLimit(
            used = used,
            cap = cap,
            remainingPercent = remPct,
            exceeded = exceeded,
            resetAtMs = resetAtMs,
            resetRemainingMs = remainingMs,
            usedPercent = usedPct,
        )
    }

    @JvmStatic
    fun parseWindowLimit(obj: JSONObject?, nowMs: Long): WindowLimit? {
        if (obj == null) return null
        val used = parseJsonDouble(obj.opt("used"))
        val cap = parseJsonDouble(obj.opt("cap"))
        if (used == null && cap == null) return null
        val u = used ?: 0.0
        val c = cap ?: 0.0
        val exceeded = obj.optBoolean("exceeded", false)
        val resetAtMs = parseResetTimestampMs(obj.opt("resetAt"), nowMs)
        return buildWindowLimit(u, c, exceeded, resetAtMs, nowMs)
    }

    @JvmStatic
    fun resolveMonthlyWindowLimit(
        explicit: WindowLimit?,
        hasMonthlyCredits: Boolean,
        monthlyCredits: Double,
        hasTotalMonthlyCredits: Boolean,
        totalMonthlyCredits: Double,
        hasRollingWindow: Boolean,
        periodEnd: String,
        nowMs: Long,
    ): WindowLimit? {
        val periodEndMs = parseResetTimestampMs(periodEnd, nowMs)
        if (explicit != null) {
            if (explicit.resetAtMs == 0L && periodEndMs > 0L) {
                return explicit.copy(
                    resetAtMs = periodEndMs,
                    resetRemainingMs = periodEndMs - nowMs,
                )
            }
            return explicit
        }
        if (!hasMonthlyCredits || !hasTotalMonthlyCredits) return null
        val used = kotlin.math.max(0.0, totalMonthlyCredits)
        val rem = kotlin.math.max(0.0, monthlyCredits)
        val hasPlanWindow = monthlyCredits > 0.0 || hasRollingWindow
        if (!hasPlanWindow) return null
        val cap = used + rem
        if (cap <= 0.0) return null
        val exceeded = monthlyCredits <= 0.0 && used > 0.0
        return buildWindowLimit(used, cap, exceeded, periodEndMs, nowMs)
    }

    private fun openHttpsConnection(url: String, method: String = "GET"): HttpsURLConnection? {
        val conn = (URL(url).openConnection() as? HttpsURLConnection) ?: return null
        conn.requestMethod = method
        conn.instanceFollowRedirects = false
        conn.connectTimeout = 8000
        conn.readTimeout = 10000
        return conn
    }

    private fun applyCommandCodeQuotaHeaders(conn: HttpsURLConnection, key: String) {
        conn.setRequestProperty("Content-Type", "application/json")
        conn.setRequestProperty("Accept", "application/json")
        conn.setRequestProperty("Authorization", "Bearer $key")
        conn.setRequestProperty("User-Agent", "cli")
        conn.setRequestProperty("x-command-code-version", "1.99.0")
        conn.setRequestProperty("x-cli-environment", "production")
        conn.setRequestProperty("x-cli-surface", "desktop")
        conn.setRequestProperty("x-cli-surface-version", "0.2.8")
    }

    private fun redactCommandCodeSecret(text: String, secret: String): String {
        if (secret.isEmpty()) return text
        return text.replace(secret, "[redacted]")
    }

    private fun commandCodeQuotaGet(base: String, key: String, path: String): Pair<JSONObject?, Int> {
        var conn: HttpsURLConnection? = null
        return try {
            conn = openHttpsConnection("$base$path", "GET") ?: return Pair(null, -1)
            applyCommandCodeQuotaHeaders(conn, key)
            val status = conn.responseCode
            if (status !in 200..299) return Pair(null, status)
            val body = conn.inputStream.bufferedReader(StandardCharsets.UTF_8).use { it.readText() }
            Pair(JSONObject(body), status)
        } catch (_: Throwable) {
            Pair(null, -1)
        } finally {
            try {
                conn?.disconnect()
            } catch (_: Throwable) {
            }
        }
    }

    @JvmStatic
    fun fetchQuota(
        apiKey: String,
        apiBaseUrl: String = DEFAULT_API_BASE_URL,
        orgId: String = "",
    ): QuotaStatus {
        val nowMs = System.currentTimeMillis()
        val key = apiKey.trim()
        if (key.isEmpty()) {
            return QuotaStatus(ok = false, fetchedAtMs = nowMs, error = "CommandCode API key cannot be empty")
        }
        val base = AiProfileStore.trimTrailingSlashes(apiBaseUrl.ifBlank { DEFAULT_API_BASE_URL })
        var ok = false
        var error = ""
        var monthly = 0.0
        var purchased = 0.0
        var free = 0.0
        var totalMonthly = 0.0
        var belowThreshold = false
        var limited = false
        var planId = ""
        var subStatus = ""
        var periodEnd = ""
        var fiveHour: WindowLimit? = null
        var weekly: WindowLimit? = null
        var explicitMonthly: WindowLimit? = null
        var hasMonthlyCredits = false
        var hasTotalMonthlyCredits = false

        val (creditsObj, cStatus) = commandCodeQuotaGet(base, key, CREDITS_PATH)
        if (cStatus == 401 || cStatus == 403) {
            return QuotaStatus(
                ok = false,
                fetchedAtMs = nowMs,
                error = redactCommandCodeSecret("CommandCode quota unauthorized (HTTP $cStatus)", key),
            )
        }
        if (creditsObj != null) {
            ok = true
            creditsObj.optJSONObject("credits")?.let { cr ->
                parseJsonDouble(cr.opt("monthlyCredits"))?.let {
                    monthly = it
                    hasMonthlyCredits = true
                }
                parseJsonDouble(cr.opt("purchasedCredits"))?.let { purchased = it }
                parseJsonDouble(cr.opt("freeCredits"))?.let { free = it }
                belowThreshold = cr.optBoolean("belowThreshold", false)
            }
            creditsObj.optJSONObject("windowLimits")?.let { wl ->
                limited = wl.optBoolean("limited", false)
                fiveHour = parseWindowLimit(wl.optJSONObject("fiveHour"), nowMs)
                weekly = parseWindowLimit(wl.optJSONObject("weekly"), nowMs)
                explicitMonthly = parseWindowLimit(wl.optJSONObject("monthly"), nowMs)
            }
        }

        val (subRaw, sStatus) = commandCodeQuotaGet(base, key, SUBSCRIPTIONS_PATH)
        if (sStatus == 401 || sStatus == 403) {
            return QuotaStatus(
                ok = false,
                fetchedAtMs = nowMs,
                error = redactCommandCodeSecret("CommandCode quota unauthorized (HTTP $sStatus)", key),
            )
        }
        if (subRaw != null) {
            ok = true
            val subObj = subRaw.optJSONObject("subscription") ?: subRaw
            planId = subObj.optCleanString("planId").ifBlank { subObj.optCleanString("plan") }
            subStatus = subObj.optCleanString("status")
            periodEnd = subObj.optCleanString("currentPeriodEnd").ifBlank { subObj.optCleanString("periodEnd") }
        }

        val summaryPath = if (orgId.trim().isNotEmpty()) {
            "$USAGE_SUMMARY_PATH?orgId=${URLEncoder.encode(orgId.trim(), "UTF-8")}"
        } else {
            USAGE_SUMMARY_PATH
        }
        val (sumRaw, uStatus) = commandCodeQuotaGet(base, key, summaryPath)
        if (uStatus == 401 || uStatus == 403) {
            return QuotaStatus(
                ok = false,
                fetchedAtMs = nowMs,
                error = redactCommandCodeSecret("CommandCode quota unauthorized (HTTP $uStatus)", key),
            )
        }
        if (sumRaw != null) {
            ok = true
            parseJsonDouble(sumRaw.opt("totalMonthlyCredits"))?.let {
                totalMonthly = it
                hasTotalMonthlyCredits = true
            }
        }

        val monthlyWindow = resolveMonthlyWindowLimit(
            explicit = explicitMonthly,
            hasMonthlyCredits = hasMonthlyCredits,
            monthlyCredits = monthly,
            hasTotalMonthlyCredits = hasTotalMonthlyCredits,
            totalMonthlyCredits = totalMonthly,
            hasRollingWindow = fiveHour != null || weekly != null,
            periodEnd = periodEnd,
            nowMs = nowMs,
        )

        if (!ok) {
            error = "Unable to read CommandCode quota endpoints"
        }
        return QuotaStatus(
            ok = ok,
            fetchedAtMs = nowMs,
            planId = planId,
            subscriptionStatus = subStatus,
            periodEnd = periodEnd,
            monthlyCredits = monthly,
            purchasedCredits = purchased,
            freeCredits = free,
            totalMonthlyCredits = totalMonthly,
            belowThreshold = belowThreshold,
            limited = limited,
            fiveHour = fiveHour,
            weekly = weekly,
            monthly = monthlyWindow,
            error = error,
        )
    }

    @JvmStatic
    fun syncQuotaAsync(
        context: Context?,
        accountId: String?,
        force: Boolean = true,
        onResult: ((String, String, QuotaStatus?) -> Unit)? = null,
    ) {
        val id = accountId?.trim().orEmpty()
        if (context == null || id.isEmpty()) {
            onResult?.invoke(id, "CommandCode account not found.", null)
            return
        }
        val appCtx = context.applicationContext ?: context
        val worker = Thread({
            val spec = AiProfileStore.extractSpecs(AiModelManager.getConfig(appCtx))
                .firstOrNull { it.id == id && "commandcode".equals(it.providerId, ignoreCase = true) && it.apiKey.isNotEmpty() }
            if (spec == null) {
                onResult?.invoke(id, "CommandCode account not found.", null)
                return@Thread
            }
            val cached = quotaCache[id]
            if (!force && cached != null && cached.ok && System.currentTimeMillis() - cached.fetchedAtMs < 60_000L) {
                onResult?.invoke(id, cached.error, cached)
                return@Thread
            }
            val raw = spec.rawJson ?: JSONObject()
            val orgId = raw.optCleanString("commandCodeOrgId")
            val status = fetchQuota(
                apiKey = spec.apiKey,
                apiBaseUrl = spec.baseUrl.ifBlank { DEFAULT_API_BASE_URL },
                orgId = orgId,
            )
            if (status.ok) {
                quotaCache[id] = status
                if (status.planId.isNotEmpty()) {
                    AiModelManager.updateConfigLocked(appCtx) { cfg ->
                        val profiles = cfg.optJSONArray("profiles")
                        if (profiles != null) {
                            for (i in 0 until profiles.length()) {
                                val p = profiles.optJSONObject(i) ?: continue
                                if (p.optString("id", "") == id) {
                                    p.put("commandCodePlanId", status.planId)
                                    break
                                }
                            }
                        }
                        cfg
                    }
                }
            }
            onResult?.invoke(id, status.error, status)
        }, "CommandCodeQuotaSync")
        worker.isDaemon = true
        worker.start()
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
        add("deepseek/deepseek-v4.1-flash", "DeepSeek V4.1 Flash", true, 1048576, 32768, listOf("none", "low", "high", "max"), "high")
        add("deepseek/deepseek-v4-pro", "DeepSeek V4 Pro", true, 1048576, 32768, listOf("none", "high", "max"), "high")
        add("moonshotai/Kimi-K3.1-Pro", "Kimi K3.1 Pro", true, 1048576, 32768, listOf("low", "high", "max"), "high")
        add("z-ai/glm-5.3-flash", "GLM-5.3 Flash", true, 1048576, 32768, listOf("low", "high", "max"), "high")
        add("claude-sonnet-5-5", "Claude Sonnet 5.5", true, 1048576, 32768, listOf("low", "medium", "high", "xhigh", "max"), "medium")
        add("gpt-6.2-sol", "GPT-6.2 Sol", true, 1048576, 32768, listOf("low", "medium", "high", "xhigh", "max"), "medium")
        return arr
    }
}

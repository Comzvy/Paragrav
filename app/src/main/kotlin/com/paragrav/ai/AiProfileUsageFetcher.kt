package com.paragrav.ai

import android.content.Context
import com.paragrav.oauth.CommandCodeAuthManager
import com.paragrav.oauth.XaiAuthManager
import org.json.JSONArray
import org.json.JSONObject
import java.io.ByteArrayOutputStream
import java.io.InputStream
import java.net.URI
import java.net.URL
import java.nio.charset.StandardCharsets
import java.util.Locale
import javax.net.ssl.HttpsURLConnection
import kotlin.math.round

/**
 * Live remaining-usage lookups for BYOK profiles whose provider exposes a balance or quota API.
 * Mirrors [go/internal/byok/quota.go] so Android and Desktop return the same JSON contract.
 */
object AiProfileUsageFetcher {

    const val OPENROUTER_API_BASE = "https://openrouter.ai/api/v1"
    const val DEEPSEEK_API_BASE = "https://api.deepseek.com"
    private const val MAX_BODY_CHARS = 512 * 1024

    fun supportsProvider(providerId: String?): Boolean {
        return when (providerId?.trim()?.lowercase(Locale.US)) {
            "commandcode", "xai", "openrouter", "deepseek" -> true
            else -> false
        }
    }

    fun resolveOpenRouterQuotaUrls(rawBaseUrl: String?): Pair<String, String>? {
        var base = AiProfileStore.trimTrailingSlashes(rawBaseUrl?.trim().orEmpty())
        if (base.isEmpty()) base = OPENROUTER_API_BASE
        base = stripSuffix(base, "/chat/completions")
        val uri = parseHttps(base) ?: return null
        val path = uri.path.orEmpty().trimEnd('/')
        val host = uri.host?.lowercase(Locale.US) ?: return null
        val versioned = when {
            path.lowercase(Locale.US).endsWith("/v1") -> path
            path.lowercase(Locale.US).endsWith("/api") -> "$path/v1"
            path.isEmpty() && host == "openrouter.ai" -> "/api/v1"
            path.isEmpty() -> "/v1"
            else -> "$path/v1"
        }
        val root = rebuild(uri, versioned)
        return Pair("$root/key", "$root/credits")
    }

    fun resolveDeepSeekBalanceUrl(rawBaseUrl: String?): String? {
        var base = AiProfileStore.trimTrailingSlashes(rawBaseUrl?.trim().orEmpty())
        if (base.isEmpty()) base = DEEPSEEK_API_BASE
        base = stripSuffix(base, "/chat/completions")
        base = stripSuffix(base, "/v1")
        val uri = parseHttps(base) ?: return null
        val path = uri.path.orEmpty().trimEnd('/')
        return rebuild(uri, "$path/user/balance")
    }

    fun parseOpenRouterKeyJson(raw: JSONObject, nowMs: Long): JSONObject {
        val data = raw.optJSONObject("data") ?: raw
        val hasLimit = data.has("limit") && !data.isNull("limit") && parseDouble(data.opt("limit")) != null
        val limit = parseDouble(data.opt("limit")) ?: 0.0
        val limitRemaining = parseDouble(data.opt("limit_remaining")) ?: 0.0
        val pct = if (hasLimit && limit > 0.0) {
            round((limitRemaining / limit).coerceIn(0.0, 1.0) * 100.0).toInt()
        } else {
            -1
        }
        val out = JSONObject()
            .put("ok", true)
            .put("fetchedAtMs", nowMs)
            .put("isFreeTier", data.optBoolean("is_free_tier", false))
            .put("hasLimit", hasLimit)
            .put("limit", if (hasLimit) limit else 0.0)
            .put("limitRemaining", limitRemaining)
            .put("remainingPercent", pct)
            .put("usage", parseDouble(data.opt("usage")) ?: 0.0)
            .put("usageDaily", parseDouble(data.opt("usage_daily")) ?: 0.0)
            .put("usageWeekly", parseDouble(data.opt("usage_weekly")) ?: 0.0)
            .put("usageMonthly", parseDouble(data.opt("usage_monthly")) ?: 0.0)
            .put("hasCredits", false)
            .put("totalCredits", 0.0)
            .put("totalUsage", 0.0)
            .put("creditsRemaining", 0.0)
        val label = optTrimmed(data, "label")
        if (label.isNotEmpty()) out.put("label", label)
        val reset = if (data.has("limit_reset") && !data.isNull("limit_reset")) optTrimmed(data, "limit_reset") else ""
        if (reset.isNotEmpty() && !reset.equals("null", ignoreCase = true)) out.put("limitReset", reset)
        return out
    }

    fun mergeOpenRouterCreditsJson(quota: JSONObject, raw: JSONObject) {
        val data = raw.optJSONObject("data") ?: raw
        val hasCredits = data.has("total_credits") && !data.isNull("total_credits") && parseDouble(data.opt("total_credits")) != null
        val hasUsage = data.has("total_usage") && !data.isNull("total_usage") && parseDouble(data.opt("total_usage")) != null
        if (!hasCredits && !hasUsage) return
        val totalCredits = parseDouble(data.opt("total_credits")) ?: 0.0
        val totalUsage = parseDouble(data.opt("total_usage")) ?: 0.0
        quota.put("hasCredits", true)
        quota.put("totalCredits", totalCredits)
        quota.put("totalUsage", totalUsage)
        quota.put("creditsRemaining", totalCredits - totalUsage)
    }

    fun parseDeepSeekBalanceJson(raw: JSONObject, nowMs: Long): JSONObject {
        val balances = JSONArray()
        val rows = raw.optJSONArray("balance_infos")
        if (rows != null) {
            for (i in 0 until rows.length()) {
                val row = rows.optJSONObject(i) ?: continue
                balances.put(
                    JSONObject()
                        .put("currency", optTrimmed(row, "currency"))
                        .put("totalBalance", optTrimmed(row, "total_balance"))
                        .put("grantedBalance", optTrimmed(row, "granted_balance"))
                        .put("toppedUpBalance", optTrimmed(row, "topped_up_balance")),
                )
            }
        }
        return JSONObject()
            .put("ok", true)
            .put("fetchedAtMs", nowMs)
            .put("isAvailable", raw.optBoolean("is_available", false))
            .put("balances", balances)
    }

    fun redact(text: String, secret: String): String {
        if (secret.isEmpty()) return text
        return text.replace(secret, "[redacted]")
    }

    fun fetchOpenRouterQuota(baseUrl: String, apiKey: String): JSONObject {
        val nowMs = System.currentTimeMillis()
        val key = apiKey.trim()
        if (key.isEmpty()) {
            return errorQuota("OpenRouter API key cannot be empty", nowMs)
        }
        val urls = resolveOpenRouterQuotaUrls(baseUrl)
            ?: return errorQuota("OpenRouter quota endpoint must use https.", nowMs)
        val (status, body) = httpsGet(urls.first, key)
        if (status == 401 || status == 403) {
            return errorQuota("OpenRouter quota unauthorized (HTTP $status): ${preview(body, key)}", nowMs)
        }
        if (status !in 200..299) {
            val detail = if (status < 0) redact(body, key) else preview(body, key)
            return errorQuota("OpenRouter key query failed${if (status > 0) " (HTTP $status)" else ""}: $detail", nowMs)
        }
        val parsed = try {
            parseOpenRouterKeyJson(JSONObject(body), nowMs)
        } catch (e: Exception) {
            return errorQuota("invalid OpenRouter key JSON: ${redact(e.message ?: "parse error", key)}", nowMs)
        }
        val (cStatus, cBody) = httpsGet(urls.second, key)
        if (cStatus in 200..299) {
            try {
                mergeOpenRouterCreditsJson(parsed, JSONObject(cBody))
            } catch (_: Exception) {
            }
        }
        return parsed
    }

    fun fetchDeepSeekQuota(baseUrl: String, apiKey: String): JSONObject {
        val nowMs = System.currentTimeMillis()
        val key = apiKey.trim()
        if (key.isEmpty()) {
            return errorQuota("DeepSeek API key cannot be empty", nowMs)
        }
        val balanceUrl = resolveDeepSeekBalanceUrl(baseUrl)
            ?: return errorQuota("DeepSeek quota endpoint must use https.", nowMs)
        val (status, body) = httpsGet(balanceUrl, key)
        if (status == 401 || status == 403) {
            return errorQuota("DeepSeek quota unauthorized (HTTP $status): ${preview(body, key)}", nowMs)
        }
        if (status !in 200..299) {
            val detail = if (status < 0) redact(body, key) else preview(body, key)
            return errorQuota("DeepSeek balance query failed${if (status > 0) " (HTTP $status)" else ""}: $detail", nowMs)
        }
        return try {
            parseDeepSeekBalanceJson(JSONObject(body), nowMs)
        } catch (e: Exception) {
            errorQuota("invalid DeepSeek balance JSON: ${redact(e.message ?: "parse error", key)}", nowMs)
        }
    }

    fun fetchProfileUsage(context: Context?, profileId: String?): JSONObject {
        val id = profileId?.trim().orEmpty()
        if (context == null || id.isEmpty()) {
            return JSONObject()
                .put("ok", false)
                .put("supported", false)
                .put("profileId", id)
                .put("error", "Save this profile first to check its usage/quota.")
        }
        val appCtx = context.applicationContext ?: context
        val spec = AiProfileStore.extractSpecs(AiModelManager.getConfig(appCtx))
            .firstOrNull { it.id == id }
        if (spec == null) {
            return JSONObject()
                .put("ok", false)
                .put("supported", false)
                .put("profileId", id)
                .put("error", "Save this profile first to check its usage/quota.")
        }
        val pid = spec.providerId.trim().lowercase(Locale.US)
        if (!supportsProvider(pid)) {
            return JSONObject()
                .put("ok", false)
                .put("supported", false)
                .put("providerId", pid)
                .put("profileId", spec.id)
                .put("error", "Usage/quota lookup is not supported for this provider.")
        }
        val raw = spec.rawJson ?: JSONObject()
        val hasXaiBillingCreds = pid == "xai" &&
            optTrimmed(raw, "xaiTeamId").isNotEmpty() &&
            optTrimmed(raw, "xaiManagementKey").isNotEmpty()
        if (spec.apiKey.isEmpty() && !hasXaiBillingCreds) {
            return JSONObject()
                .put("ok", false)
                .put("supported", true)
                .put("providerId", pid)
                .put("profileId", spec.id)
                .put("error", "Add an API key first to check usage/quota.")
        }
        return when (pid) {
            "commandcode" -> fetchCommandCode(appCtx, spec, raw)
            "xai" -> fetchXai(spec, raw)
            "openrouter" -> wrapProvider("openrouter", spec.id, fetchOpenRouterQuota(spec.baseUrl, spec.apiKey))
            "deepseek" -> wrapProvider("deepseek", spec.id, fetchDeepSeekQuota(spec.baseUrl, spec.apiKey))
            else -> JSONObject()
                .put("ok", false)
                .put("supported", false)
                .put("providerId", pid)
                .put("profileId", spec.id)
                .put("error", "Usage/quota lookup is not supported for this provider.")
        }
    }

    private fun fetchCommandCode(context: Context, spec: AiProfileStore.ProfileSpec, raw: JSONObject): JSONObject {
        val orgId = optTrimmed(raw, "commandCodeOrgId")
        val status = CommandCodeAuthManager.fetchQuota(
            apiKey = spec.apiKey,
            apiBaseUrl = spec.baseUrl.ifBlank { CommandCodeAuthManager.DEFAULT_API_BASE_URL },
            orgId = orgId,
        )
        if (status.ok && status.planId.isNotEmpty()) {
            AiModelManager.updateConfigLocked(context) { cfg ->
                val profiles = cfg.optJSONArray("profiles")
                if (profiles != null) {
                    for (i in 0 until profiles.length()) {
                        val p = profiles.optJSONObject(i) ?: continue
                        if (p.optString("id", "") == spec.id) {
                            p.put("commandCodePlanId", status.planId)
                            break
                        }
                    }
                }
                cfg
            }
        }
        return JSONObject()
            .put("ok", status.ok)
            .put("supported", true)
            .put("providerId", "commandcode")
            .put("profileId", spec.id)
            .put("fetchedAtMs", status.fetchedAtMs)
            .put("quota", status.toJson())
            .apply {
                if (status.error.isNotEmpty()) put("error", status.error)
            }
    }

    private fun fetchXai(spec: AiProfileStore.ProfileSpec, raw: JSONObject): JSONObject {
        val teamId = optTrimmed(raw, "xaiTeamId")
        val mgmtKey = optTrimmed(raw, "xaiManagementKey")
        val nowMs = System.currentTimeMillis()
        if (teamId.isEmpty() || mgmtKey.isEmpty()) {
            return JSONObject()
                .put("ok", false)
                .put("supported", true)
                .put("providerId", "xai")
                .put("profileId", spec.id)
                .put("fetchedAtMs", nowMs)
                .put("needsBillingConfig", true)
                .put("teamId", teamId)
                .put("error", "Add your xAI Team ID and Management API Key to view prepaid balance & monthly spend.")
        }
        val status = XaiAuthManager.fetchQuota(mgmtKey, teamId)
        return JSONObject()
            .put("ok", status.ok)
            .put("supported", true)
            .put("providerId", "xai")
            .put("profileId", spec.id)
            .put("fetchedAtMs", status.fetchedAtMs)
            .put("teamId", teamId)
            .put("quota", status.toJson())
            .apply {
                if (status.error.isNotEmpty()) put("error", status.error)
            }
    }

    private fun wrapProvider(providerId: String, profileId: String, quota: JSONObject): JSONObject {
        val out = JSONObject()
            .put("ok", quota.optBoolean("ok", false))
            .put("supported", true)
            .put("providerId", providerId)
            .put("profileId", profileId)
            .put("quota", quota)
        val fetched = quota.optLong("fetchedAtMs", 0L)
        if (fetched > 0L) out.put("fetchedAtMs", fetched)
        val err = quota.optString("error", "")
        if (err.isNotEmpty()) out.put("error", err)
        return out
    }

    private fun errorQuota(message: String, nowMs: Long): JSONObject {
        return JSONObject()
            .put("ok", false)
            .put("fetchedAtMs", nowMs)
            .put("remainingPercent", -1)
            .put("error", message)
    }

    private fun stripSuffix(raw: String, suffix: String): String {
        if (raw.lowercase(Locale.US).endsWith(suffix)) {
            return AiProfileStore.trimTrailingSlashes(raw.substring(0, raw.length - suffix.length))
        }
        return raw
    }

    private fun parseHttps(raw: String): URI? {
        return try {
            val uri = URI(raw)
            if (!uri.scheme.equals("https", ignoreCase = true)) return null
            if (uri.host.isNullOrBlank()) return null
            uri
        } catch (_: Exception) {
            null
        }
    }

    private fun rebuild(uri: URI, path: String): String {
        val port = if (uri.port > 0) ":${uri.port}" else ""
        val host = uri.host
        return "https://$host$port$path"
    }

    private fun optTrimmed(obj: JSONObject, key: String): String {
        if (!obj.has(key) || obj.isNull(key)) return ""
        return obj.optString(key, "").trim()
    }

    private fun parseDouble(raw: Any?): Double? {
        if (raw == null || raw == JSONObject.NULL) return null
        return when (raw) {
            is Number -> {
                val v = raw.toDouble()
                if (v.isNaN() || v.isInfinite()) null else v
            }
            is String -> raw.trim().toDoubleOrNull()
            else -> null
        }
    }

    private fun preview(body: String, secret: String): String {
        val clean = redact(body.trim(), secret)
        return if (clean.length > 160) clean.take(160) + "..." else clean
    }

    private fun httpsGet(url: String, apiKey: String): Pair<Int, String> {
        if (!url.lowercase(Locale.US).startsWith("https://")) {
            return Pair(-1, "quota endpoint must use https")
        }
        var conn: HttpsURLConnection? = null
        return try {
            conn = (URL(url).openConnection() as? HttpsURLConnection)
                ?: return Pair(-1, "HTTPS connection required")
            conn.requestMethod = "GET"
            conn.instanceFollowRedirects = false
            conn.connectTimeout = 8000
            conn.readTimeout = 10000
            conn.setRequestProperty("Accept", "application/json")
            conn.setRequestProperty("Authorization", "Bearer $apiKey")
            val status = conn.responseCode
            val stream = if (status in 200..299) conn.inputStream else conn.errorStream
            Pair(status, readBounded(stream))
        } catch (e: Exception) {
            Pair(-1, redact(e.message ?: "network error", apiKey))
        } finally {
            try {
                conn?.disconnect()
            } catch (_: Throwable) {
            }
        }
    }

    private fun readBounded(stream: InputStream?): String {
        if (stream == null) return ""
        return stream.use { input ->
            val buf = ByteArray(8192)
            val out = ByteArrayOutputStream()
            var remaining = MAX_BODY_CHARS
            while (remaining > 0) {
                val n = input.read(buf, 0, minOf(buf.size, remaining))
                if (n < 0) break
                out.write(buf, 0, n)
                remaining -= n
            }
            String(out.toByteArray(), StandardCharsets.UTF_8)
        }
    }
}

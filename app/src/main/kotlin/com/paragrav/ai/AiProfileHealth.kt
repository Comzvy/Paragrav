package com.paragrav.ai

import org.json.JSONArray
import org.json.JSONObject
import java.text.SimpleDateFormat
import java.util.ArrayDeque
import java.util.ArrayList
import java.util.Calendar
import java.util.Collections
import java.util.Locale
import java.util.TimeZone
import java.util.regex.Pattern

/**
 * Thread-safe health, reset-time parsing, hard-block vs transient cooldown tracking,
 * and failover event recorder for BYOK API profiles.
 */
class AiProfileHealth {

    class FailureDecision @JvmOverloads constructor(
        @JvmField val shouldFailover: Boolean,
        @JvmField val category: String,
        @JvmField val cooldownMs: Long,
        @JvmField val shortReason: String?,
        @JvmField val statusCode: Int,
        @JvmField val permanent: Boolean = false
    )

    class ProfileState {
        @JvmField var status: String = STATUS_HEALTHY
        @JvmField var lastError: String = ""
        @JvmField var lastErrorCode: Int = 0
        @JvmField var failedAtMs: Long = 0L
        @JvmField var cooldownUntilMs: Long = 0L
        @JvmField var lastSuccessAtMs: Long = 0L
        @JvmField var consecutiveFailures: Int = 0
        @JvmField var permanent: Boolean = false

        fun copy(): ProfileState {
            val s = ProfileState()
            s.status = this.status
            s.lastError = this.lastError
            s.lastErrorCode = this.lastErrorCode
            s.failedAtMs = this.failedAtMs
            s.cooldownUntilMs = this.cooldownUntilMs
            s.lastSuccessAtMs = this.lastSuccessAtMs
            s.consecutiveFailures = this.consecutiveFailures
            s.permanent = this.permanent
            return s
        }
    }

    class SwitchEvent(
        @JvmField val timestampMs: Long,
        fromId: String?,
        fromName: String?,
        toId: String?,
        toName: String?,
        reason: String?,
        modelUsed: String?
    ) {
        @JvmField val fromId: String = fromId ?: ""
        @JvmField val fromName: String = fromName ?: ""
        @JvmField val toId: String = toId ?: ""
        @JvmField val toName: String = toName ?: ""
        @JvmField val reason: String = reason ?: ""
        @JvmField val modelUsed: String = modelUsed ?: ""
    }

    private val states = LinkedHashMap<String, ProfileState>()
    private val recentSwitches = ArrayDeque<SwitchEvent>(MAX_SWITCH_EVENTS + 1)
    @Volatile
    private var persistCallback: Runnable? = null

    fun setPersistCallback(callback: Runnable?) {
        this.persistCallback = callback
    }

    private fun notifyChanged() {
        val cb = this.persistCallback ?: return
        try {
            cb.run()
        } catch (_: Throwable) {
        }
    }

    fun recordFailure(profileId: String?, decision: FailureDecision?, nowMs: Long) {
        if (profileId == null || profileId.trim().isEmpty() || decision == null) {
            return
        }
        synchronized(this) {
            val st = states.getOrPut(profileId) { ProfileState() }
            val prevConsec = st.consecutiveFailures
            val isLocal = isLocalManagedProfileId(profileId)
            val localClientLike = isLocal && (
                decision.statusCode == 400 ||
                    decision.statusCode == 404 ||
                    STATUS_EXHAUSTED == decision.category ||
                    STATUS_AUTH_ERROR == decision.category ||
                    STATUS_MODEL_ERROR == decision.category ||
                    STATUS_CLIENT_ERROR == decision.category
                )

            st.status = if (localClientLike) STATUS_CLIENT_ERROR else decision.category
            st.lastError = decision.shortReason ?: ""
            st.lastErrorCode = decision.statusCode
            st.failedAtMs = nowMs
            st.permanent = !isLocal && decision.permanent
            st.consecutiveFailures = prevConsec + 1

            if (isLocal) {
                if (localClientLike || decision.cooldownMs <= 0L) {
                    st.cooldownUntilMs = 0L
                } else {
                    val cappedCd = minOf(decision.cooldownMs, MAX_LOCAL_TRANSIENT_COOLDOWN_MS)
                    st.cooldownUntilMs = nowMs + cappedCd
                }
            } else if (decision.permanent) {
                st.cooldownUntilMs = Long.MAX_VALUE
            } else if (decision.cooldownMs > 0L) {
                var effectiveCd = decision.cooldownMs
                if (STATUS_EXHAUSTED != decision.category && STATUS_AUTH_ERROR != decision.category) {
                    val mult = 1L shl minOf(prevConsec, 3)
                    val scaled = decision.cooldownMs * mult
                    val cap = maxOf(decision.cooldownMs, 300_000L)
                    effectiveCd = minOf(scaled, cap)
                }
                st.cooldownUntilMs = nowMs + effectiveCd
            } else {
                st.cooldownUntilMs = 0L
            }
        }
        notifyChanged()
    }

    fun recordSuccess(profileId: String?, nowMs: Long) {
        if (profileId == null || profileId.trim().isEmpty()) {
            return
        }
        synchronized(this) {
            val st = states.getOrPut(profileId) { ProfileState() }
            st.status = STATUS_HEALTHY
            st.lastError = ""
            st.lastErrorCode = 0
            st.cooldownUntilMs = 0L
            st.lastSuccessAtMs = nowMs
            st.consecutiveFailures = 0
            st.permanent = false
        }
        notifyChanged()
    }

    /**
     * Clears transient errors (rate-limit, server, network, model, or auth probe recovery)
     * WITHOUT clearing [STATUS_EXHAUSTED], so free `GET /v1/models` checks
     * never re-enable an exhausted key.
     */
    fun clearTransientIfNotExhausted(profileId: String?) {
        if (profileId == null || profileId.trim().isEmpty()) {
            return
        }
        var changed = false
        synchronized(this) {
            val st = states[profileId]
            if (st != null && STATUS_EXHAUSTED != st.status && STATUS_HEALTHY != st.status) {
                st.status = STATUS_HEALTHY
                st.lastError = ""
                st.lastErrorCode = 0
                st.cooldownUntilMs = 0L
                st.consecutiveFailures = 0
                st.permanent = false
                changed = true
            }
        }
        if (changed) {
            notifyChanged()
        }
    }

    @Synchronized
    fun recordSwitchEvent(ev: SwitchEvent?) {
        if (ev == null) {
            return
        }
        recentSwitches.addFirst(ev)
        while (recentSwitches.size > MAX_SWITCH_EVENTS) {
            recentSwitches.removeLast()
        }
    }

    @Synchronized
    fun isHardBlocked(profileId: String?, nowMs: Long): Boolean {
        if (profileId == null) {
            return false
        }
        val st = states[profileId] ?: return false
        val hardCategory = STATUS_EXHAUSTED == st.status || STATUS_AUTH_ERROR == st.status
        if (!hardCategory) {
            return false
        }
        if (st.permanent) {
            return true
        }
        if (st.cooldownUntilMs > 0L && nowMs < st.cooldownUntilMs) {
            return true
        }
        st.status = STATUS_HEALTHY
        st.cooldownUntilMs = 0L
        st.permanent = false
        return false
    }

    @Synchronized
    fun isInCooldown(profileId: String?, nowMs: Long): Boolean {
        if (profileId == null) {
            return false
        }
        val st = states[profileId] ?: return false
        if (st.permanent) {
            return true
        }
        if (st.cooldownUntilMs <= 0L) {
            return false
        }
        if (nowMs >= st.cooldownUntilMs) {
            st.status = STATUS_HEALTHY
            st.cooldownUntilMs = 0L
            st.permanent = false
            return false
        }
        return true
    }

    @Synchronized
    fun getCooldownUntilMs(profileId: String?): Long {
        if (profileId == null) return 0L
        val st = states[profileId]
        return st?.cooldownUntilMs ?: 0L
    }

    @Synchronized
    fun getEarliestHardBlockResetMs(profileIds: List<String>?, nowMs: Long): Long {
        if (profileIds == null) {
            return 0L
        }
        var earliest = 0L
        for (id in profileIds) {
            if (!isHardBlocked(id, nowMs)) {
                continue
            }
            val st = states[id]
            if (st != null && !st.permanent && st.cooldownUntilMs > nowMs) {
                val rem = st.cooldownUntilMs - nowMs
                if (earliest == 0L || rem < earliest) {
                    earliest = rem
                }
            }
        }
        return earliest
    }

    @Synchronized
    fun getState(profileId: String?): ProfileState {
        val st = if (profileId != null) states[profileId] else null
        return st?.copy() ?: ProfileState()
    }

    @Synchronized
    fun getRecentSwitches(): List<SwitchEvent> {
        return Collections.unmodifiableList(ArrayList(recentSwitches))
    }

    fun clearProfile(profileId: String?) {
        val removed = synchronized(this) {
            profileId != null && states.remove(profileId) != null
        }
        if (removed) {
            notifyChanged()
        }
    }

    fun clearAll() {
        synchronized(this) {
            states.clear()
            recentSwitches.clear()
        }
        notifyChanged()
    }

    @Synchronized
    fun toPersistJson(nowMs: Long): String {
        val root = JSONObject()
        try {
            val profilesObj = JSONObject()
            for ((pid, st) in states) {
                if (!isInCooldown(pid, nowMs)) {
                    continue
                }
                val pObj = JSONObject()
                pObj.put("status", st.status)
                pObj.put("lastError", st.lastError)
                pObj.put("lastErrorCode", st.lastErrorCode)
                pObj.put("failedAtMs", st.failedAtMs)
                pObj.put("cooldownUntilMs", if (st.permanent) 0L else st.cooldownUntilMs)
                pObj.put("lastSuccessAtMs", st.lastSuccessAtMs)
                pObj.put("consecutiveFailures", st.consecutiveFailures)
                pObj.put("permanent", st.permanent)
                profilesObj.put(pid, pObj)
            }
            root.put("profiles", profilesObj)
        } catch (_: Exception) {
        }
        return root.toString()
    }

    @Synchronized
    fun loadFromPersistJson(rawJson: String?, nowMs: Long) {
        if (rawJson == null || rawJson.trim().isEmpty()) {
            return
        }
        try {
            val root = JSONObject(rawJson)
            val profilesObj = root.optJSONObject("profiles") ?: return
            val keys = profilesObj.keys()
            while (keys.hasNext()) {
                val pid = keys.next()
                if (pid.isNullOrBlank() || states.containsKey(pid) || isLocalManagedProfileId(pid)) {
                    continue
                }
                val pObj = profilesObj.optJSONObject(pid) ?: continue
                val perm = pObj.optBoolean("permanent", false)
                val until = pObj.optLong("cooldownUntilMs", 0L)
                if (!perm && until <= nowMs) {
                    continue
                }
                val st = ProfileState()
                st.status = pObj.optString("status", STATUS_EXHAUSTED)
                st.lastError = pObj.optString("lastError", "")
                st.lastErrorCode = pObj.optInt("lastErrorCode", 0)
                st.failedAtMs = pObj.optLong("failedAtMs", nowMs)
                st.cooldownUntilMs = if (perm) Long.MAX_VALUE else until
                st.lastSuccessAtMs = pObj.optLong("lastSuccessAtMs", 0L)
                st.consecutiveFailures = pObj.optInt("consecutiveFailures", 1)
                st.permanent = perm
                states[pid] = st
            }
        } catch (_: Exception) {
        }
    }

    @Synchronized
    fun toStatusJson(nowMs: Long, activeProfileId: String?): JSONObject {
        val root = JSONObject()
        try {
            root.put("ok", true)
            root.put("nowMs", nowMs)
            root.put("activeProfileId", activeProfileId ?: "")

            val profilesObj = JSONObject()
            for ((pid, st) in states) {
                val inCd = isInCooldown(pid, nowMs)
                val hardBlocked = isHardBlocked(pid, nowMs)
                val remainingMs = if (!inCd || st.permanent) 0L else maxOf(0L, st.cooldownUntilMs - nowMs)

                val pObj = JSONObject()
                pObj.put("status", if (inCd) st.status else STATUS_HEALTHY)
                pObj.put("inCooldown", inCd)
                pObj.put("permanent", inCd && st.permanent)
                pObj.put("hardBlocked", hardBlocked)
                pObj.put("cooldownRemainingMs", remainingMs)
                pObj.put("cooldownUntilMs", if (inCd && !st.permanent) st.cooldownUntilMs else 0L)
                pObj.put("lastError", st.lastError)
                pObj.put("lastErrorCode", st.lastErrorCode)
                pObj.put("failedAtMs", st.failedAtMs)
                pObj.put("lastSuccessAtMs", st.lastSuccessAtMs)
                pObj.put("consecutiveFailures", st.consecutiveFailures)
                profilesObj.put(pid, pObj)
            }
            root.put("profiles", profilesObj)

            val switchesArr = JSONArray()
            for (ev in recentSwitches) {
                val sObj = JSONObject()
                sObj.put("timestampMs", ev.timestampMs)
                sObj.put("fromId", ev.fromId)
                sObj.put("fromName", ev.fromName)
                sObj.put("toId", ev.toId)
                sObj.put("toName", ev.toName)
                sObj.put("reason", ev.reason)
                sObj.put("modelUsed", ev.modelUsed)
                switchesArr.put(sObj)
            }
            root.put("recentSwitches", switchesArr)
        } catch (_: Exception) {
        }
        return root
    }

    companion object {
        const val STATUS_HEALTHY = "healthy"
        const val STATUS_EXHAUSTED = "exhausted"
        const val STATUS_RATE_LIMITED = "rate_limited"
        const val STATUS_AUTH_ERROR = "auth_error"
        const val STATUS_SERVER_ERROR = "server_error"
        const val STATUS_MODEL_ERROR = "model_error"
        const val STATUS_NETWORK_ERROR = "network_error"
        const val STATUS_CLIENT_ERROR = "client_error"
        const val LOCAL_HUGGINGFACE_PROFILE_ID = "local-huggingface"
        const val MAX_LOCAL_TRANSIENT_COOLDOWN_MS = 5_000L

        private const val MAX_SWITCH_EVENTS = 10
        private const val MAX_PARSED_RESET_MS = 7L * 86_400_000L
        private val INSTANCE = AiProfileHealth()
        private val UTC_TZ: TimeZone = TimeZone.getTimeZone("UTC")
        private val GMT_TZ: TimeZone = TimeZone.getTimeZone("GMT")

        private val ISO_DATE_FMT = object : ThreadLocal<SimpleDateFormat>() {
            override fun initialValue(): SimpleDateFormat =
                SimpleDateFormat("yyyy-MM-dd'T'HH:mm:ss", Locale.US).apply {
                    timeZone = UTC_TZ
                }
        }

        private val RFC_DATE_FMT = object : ThreadLocal<SimpleDateFormat>() {
            override fun initialValue(): SimpleDateFormat =
                SimpleDateFormat("EEE, dd MMM yyyy HH:mm:ss z", Locale.US).apply {
                    timeZone = GMT_TZ
                }
        }

        private val RELATIVE_HMS_PATTERN: Pattern = Pattern.compile(
            "\\bin\\s+(\\d+)\\s*h(?:ours?|rs?)?\\b(?:\\s*(?:,|and)?\\s*(\\d+)\\s*m(?:in(?:utes?|s)?)?\\b)?(?:\\s*(?:,|and)?\\s*(\\d+)\\s*s(?:ec(?:onds?|s)?)?\\b)?",
            Pattern.CASE_INSENSITIVE
        )
        private val RELATIVE_MS_PATTERN: Pattern = Pattern.compile(
            "\\bin\\s+(\\d+)\\s*m(?:in(?:utes?|s)?)?\\b(?:\\s*(?:,|and)?\\s*(\\d+)\\s*s(?:ec(?:onds?|s)?)?\\b)?",
            Pattern.CASE_INSENSITIVE
        )
        private val RELATIVE_S_PATTERN: Pattern = Pattern.compile(
            "(?:\\bin|retry(?:\\s+again)?\\s+in)\\s+(\\d+(?:\\.\\d+)?)\\s*(s(?:ec(?:onds?|s)?)?|m(?:in(?:utes?|s)?)?|h(?:ours?|rs?)?)\\b",
            Pattern.CASE_INSENSITIVE
        )
        private val UTC_CLOCK_PATTERN: Pattern = Pattern.compile(
            "resets?\\s+(?:at\\s+)?(\\d{1,2}):(\\d{2})(?::(\\d{2}))?\\s*UTC\\b",
            Pattern.CASE_INSENSITIVE
        )
        private val ISO_UTC_PATTERN: Pattern = Pattern.compile(
            "(\\d{4}-\\d{2}-\\d{2}T\\d{2}:\\d{2}:\\d{2})(?:\\.\\d+)?Z"
        )
        private val WHITESPACE_PATTERN: Pattern = Pattern.compile("\\s+")

        @JvmStatic
        fun isLocalManagedProfileId(profileId: String?): Boolean {
            if (profileId == null) {
                return false
            }
            val id = profileId.trim().lowercase(Locale.US)
            return LOCAL_HUGGINGFACE_PROFILE_ID == id || id.startsWith("local-huggingface-")
        }

        @JvmStatic
        fun getInstance(): AiProfileHealth = INSTANCE

        @JvmStatic
        fun classifyHttpFailure(
            statusCode: Int,
            responseBody: String?,
            retryAfterHeader: String?,
            configuredCooldownMs: Long
        ): FailureDecision {
            return classifyHttpFailure(
                statusCode, responseBody, retryAfterHeader,
                configuredCooldownMs, System.currentTimeMillis()
            )
        }

        @JvmStatic
        fun classifyHttpFailure(
            statusCode: Int,
            responseBody: String?,
            retryAfterHeader: String?,
            configuredCooldownMs: Long,
            nowMs: Long
        ): FailureDecision {
            val baseCd = clampCooldown(configuredCooldownMs)
            val bodyLower = responseBody?.lowercase(Locale.US) ?: ""
            val preview = extractShortError(responseBody)

            if (statusCode == 401) {
                val cd = maxOf(baseCd, 86_400_000L)
                return FailureDecision(
                    true, STATUS_AUTH_ERROR, cd,
                    formatReason(statusCode, "Invalid/expired API key", preview), statusCode, true
                )
            }
            if (statusCode == 402) {
                val cd = maxOf(baseCd, 86_400_000L)
                return FailureDecision(
                    true, STATUS_EXHAUSTED, cd,
                    formatReason(statusCode, "Credit/payment required", preview), statusCode, true
                )
            }
            if (statusCode == 403) {
                val isQuotaOrBilling = containsAny(
                    bodyLower,
                    "quota", "credit", "balance", "billing", "limit", "exhausted",
                    "budget", "suspended", "used up", "payment", "resource_exhausted"
                )
                if (isQuotaOrBilling) {
                    val resetMs = parseResetDurationMs(retryAfterHeader, responseBody, nowMs)
                    if (resetMs > 0L) {
                        return FailureDecision(
                            true, STATUS_EXHAUSTED, resetMs,
                            formatReason(statusCode, "Quota/credit exhausted", preview), statusCode, false
                        )
                    }
                    return FailureDecision(
                        true, STATUS_EXHAUSTED, maxOf(baseCd, 86_400_000L),
                        formatReason(statusCode, "Quota/access denied", preview), statusCode, true
                    )
                }
                return FailureDecision(
                    true, STATUS_AUTH_ERROR, maxOf(baseCd, 86_400_000L),
                    formatReason(statusCode, "API key rejected", preview), statusCode, true
                )
            }
            if (statusCode == 429) {
                val explicitExhaustion = containsAny(
                    bodyLower,
                    "insufficient_quota", "exceeded your current quota", "credit", "balance",
                    "billing", "spend limit", "budget", "payment", "used up",
                    "daily limit", "free usage", "monthly limit", "usage limit",
                    "out of credits", "perday", "per day", "rpd", "resets at"
                )
                val isPerMinuteBurst = containsAny(
                    bodyLower,
                    "per minute", "perminute", "rpm", "tpm",
                    "requests per minute", "tokens per minute", "too many requests per"
                )
                val quotaHint = containsAny(bodyLower, "quota", "resource_exhausted")

                if (explicitExhaustion || (quotaHint && !isPerMinuteBurst)) {
                    val resetMs = parseResetDurationMs(retryAfterHeader, responseBody, nowMs)
                    if (resetMs > 0L) {
                        return FailureDecision(
                            true, STATUS_EXHAUSTED, resetMs,
                            formatReason(statusCode, "Quota/credit exhausted", preview), statusCode, false
                        )
                    }
                    return FailureDecision(
                        true, STATUS_EXHAUSTED, maxOf(baseCd, 21_600_000L),
                        formatReason(statusCode, "Quota/credit exhausted", preview), statusCode, true
                    )
                }

                val retryMs = parseResetDurationMs(retryAfterHeader, responseBody, nowMs)
                val cd = if (retryMs > 0L) minOf(retryMs, 1_800_000L) else minOf(baseCd, 60_000L)
                return FailureDecision(
                    true, STATUS_RATE_LIMITED, cd,
                    formatReason(statusCode, "Rate limited", preview), statusCode, false
                )
            }
            if (statusCode == 500 || statusCode == 502 || statusCode == 503 || statusCode == 504 ||
                statusCode in 520..529
            ) {
                val cd = minOf(baseCd, 30_000L)
                return FailureDecision(
                    true, STATUS_SERVER_ERROR, cd,
                    formatReason(statusCode, "Upstream server error", preview), statusCode, false
                )
            }
            if ((statusCode == 400 || statusCode == 422) &&
                OutputLimitGuard.isMaxOutputTokensValidationError(statusCode, responseBody) &&
                !containsAny(
                    bodyLower,
                    "insufficient_quota", "quota_exceeded", "resource_exhausted", "credit balance", "billing"
                )
            ) {
                return FailureDecision(
                    false, STATUS_CLIENT_ERROR, 0L,
                    formatReason(statusCode, "Bad request", preview), statusCode, false
                )
            }
            if (statusCode == 400 || statusCode == 404) {
                if (containsAny(
                        bodyLower,
                        "exceed_context_size", "exceeds the available context", "context_length_exceeded",
                        "maximum context length", "context window", "json schema error"
                    )
                ) {
                    return FailureDecision(
                        false, STATUS_CLIENT_ERROR, 0L,
                        formatReason(statusCode, "Context/request error", preview), statusCode, false
                    )
                }
                if (containsAny(
                        bodyLower,
                        "credit balance", "insufficient", "quota", "billing", "balance",
                        "payment", "spend limit", "budget", "account suspended",
                        "out of credits", "no credits", "used up"
                    )
                ) {
                    return FailureDecision(
                        true, STATUS_EXHAUSTED, maxOf(baseCd, 86_400_000L),
                        formatReason(statusCode, "Credit/billing exhausted", preview), statusCode, true
                    )
                }
                if (containsAny(
                        bodyLower,
                        "api_key_invalid", "api key not valid", "invalid api key",
                        "invalid_api_key", "key expired", "unauthorized",
                        "permission denied", "authentication"
                    )
                ) {
                    return FailureDecision(
                        true, STATUS_AUTH_ERROR, maxOf(baseCd, 86_400_000L),
                        formatReason(statusCode, "Invalid/expired API key", preview), statusCode, true
                    )
                }
                if (containsAny(
                        bodyLower,
                        "model_not_found", "model not found", "not_found_error",
                        "does not exist", "not supported", "is not found for api version"
                    )
                ) {
                    return FailureDecision(
                        true, STATUS_MODEL_ERROR, 30_000L,
                        formatReason(statusCode, "Model unavailable", preview), statusCode, false
                    )
                }
                return FailureDecision(
                    false, STATUS_CLIENT_ERROR, 0L,
                    formatReason(statusCode, "Bad request", preview), statusCode, false
                )
            }
            return FailureDecision(
                false, STATUS_CLIENT_ERROR, 0L,
                formatReason(statusCode, "HTTP error", preview), statusCode, false
            )
        }

        /**
         * Profile-aware HTTP failure classification that guarantees managed local profiles
         * (`local-huggingface`) are never permanently exhausted or hijacked onto cloud failover
         * due to per-request HTTP 400 context/schema/unsupported errors.
         */
        @JvmStatic
        fun classifyHttpFailureForProfile(
            profileId: String?,
            statusCode: Int,
            responseBody: String?,
            retryAfterHeader: String?,
            configuredCooldownMs: Long,
            nowMs: Long
        ): FailureDecision {
            val base = classifyHttpFailure(
                statusCode, responseBody, retryAfterHeader, configuredCooldownMs, nowMs
            )
            if (!isLocalManagedProfileId(profileId)) {
                return base
            }
            if (statusCode == 400 || statusCode == 404 ||
                STATUS_EXHAUSTED == base.category ||
                STATUS_AUTH_ERROR == base.category ||
                STATUS_MODEL_ERROR == base.category ||
                STATUS_CLIENT_ERROR == base.category
            ) {
                return FailureDecision(false, STATUS_CLIENT_ERROR, 0L, base.shortReason, statusCode, false)
            }
            val cappedCd = minOf(maxOf(0L, base.cooldownMs), MAX_LOCAL_TRANSIENT_COOLDOWN_MS)
            return FailureDecision(false, base.category, cappedCd, base.shortReason, statusCode, false)
        }

        @JvmStatic
        fun classifyNetworkFailure(t: Throwable?, configuredCooldownMs: Long): FailureDecision {
            val baseCd = clampCooldown(configuredCooldownMs)
            val cd = minOf(baseCd, 30_000L)
            val rawMsg = t?.message?.trim()
            var msg = if (!rawMsg.isNullOrEmpty()) {
                rawMsg
            } else {
                t?.javaClass?.simpleName ?: "Network error"
            }
            if (msg.length > 140) {
                msg = msg.substring(0, 140) + "..."
            }
            return FailureDecision(true, STATUS_NETWORK_ERROR, cd, "Network error: $msg", 0, false)
        }

        /**
         * Parses reset duration (in milliseconds) from `Retry-After` header or provider error body
         * (relative durations like `"in 7 h 23 min"`, UTC wall clock like `"resets at 00:00 UTC"`,
         * or ISO-8601 timestamps). Returns `0` when no reset time is specified.
         */
        @JvmStatic
        internal fun parseResetDurationMs(retryAfterHeader: String?, responseBody: String?, nowMs: Long): Long {
            val hdrMs = parseRetryAfterMs(retryAfterHeader, nowMs)
            if (hdrMs > 0L) {
                return hdrMs
            }
            if (responseBody == null || responseBody.trim().isEmpty()) {
                return 0L
            }

            val mHms = RELATIVE_HMS_PATTERN.matcher(responseBody)
            if (mHms.find()) {
                val h = parseLongSafe(mHms.group(1))
                val m = parseLongSafe(mHms.group(2))
                val s = parseLongSafe(mHms.group(3))
                val ms = ((h * 3600L) + (m * 60L) + s) * 1000L
                if (ms > 0L) {
                    return clampParsedReset(ms)
                }
            }

            val mMs = RELATIVE_MS_PATTERN.matcher(responseBody)
            if (mMs.find()) {
                val m = parseLongSafe(mMs.group(1))
                val s = parseLongSafe(mMs.group(2))
                val ms = ((m * 60L) + s) * 1000L
                if (ms > 0L) {
                    return clampParsedReset(ms)
                }
            }

            val mS = RELATIVE_S_PATTERN.matcher(responseBody)
            if (mS.find()) {
                try {
                    val vStr = mS.group(1)
                    val uStr = mS.group(2)
                    if (vStr != null && uStr != null) {
                        val valNum = vStr.toDouble()
                        val unit = uStr.lowercase(Locale.US)
                        val mult = when {
                            unit.startsWith("h") -> 3_600_000L
                            unit.startsWith("m") -> 60_000L
                            else -> 1000L
                        }
                        val ms = Math.round(valNum * mult)
                        if (ms > 0L) {
                            return clampParsedReset(ms)
                        }
                    }
                } catch (_: NumberFormatException) {
                }
            }

            val mUtc = UTC_CLOCK_PATTERN.matcher(responseBody)
            if (mUtc.find()) {
                val hour = parseLongSafe(mUtc.group(1)).toInt()
                val min = parseLongSafe(mUtc.group(2)).toInt()
                val sec = parseLongSafe(mUtc.group(3)).toInt()
                if (hour in 0..23 && min in 0..59 && sec in 0..59) {
                    val cal = Calendar.getInstance(UTC_TZ)
                    cal.timeInMillis = nowMs
                    cal.set(Calendar.HOUR_OF_DAY, hour)
                    cal.set(Calendar.MINUTE, min)
                    cal.set(Calendar.SECOND, sec)
                    cal.set(Calendar.MILLISECOND, 0)
                    var target = cal.timeInMillis
                    if (target <= nowMs) {
                        target += 86_400_000L
                    }
                    return clampParsedReset(target - nowMs)
                }
            }

            val mIso = ISO_UTC_PATTERN.matcher(responseBody)
            while (mIso.find()) {
                try {
                    val isoStr = mIso.group(1)
                    if (isoStr != null) {
                        val d = ISO_DATE_FMT.get()?.parse(isoStr)
                        if (d != null) {
                            val delta = d.time - nowMs
                            if (delta > 0L) {
                                return clampParsedReset(delta)
                            }
                        }
                    }
                } catch (_: Exception) {
                }
            }

            return 0L
        }

        private fun clampParsedReset(ms: Long): Long {
            if (ms < 15_000L) {
                return 15_000L
            }
            return minOf(ms, MAX_PARSED_RESET_MS)
        }

        private fun parseLongSafe(s: String?): Long {
            if (s.isNullOrEmpty()) {
                return 0L
            }
            return try {
                s.toLong()
            } catch (_: NumberFormatException) {
                0L
            }
        }

        private fun clampCooldown(ms: Long): Long {
            if (ms <= 0L) {
                return 300_000L
            }
            if (ms < 30_000L) {
                return 30_000L
            }
            return minOf(ms, 86_400_000L)
        }

        private fun parseRetryAfterMs(retryAfterHeader: String?, nowMs: Long): Long {
            if (retryAfterHeader == null) {
                return 0L
            }
            val trimmed = retryAfterHeader.trim()
            if (trimmed.isEmpty()) {
                return 0L
            }
            try {
                val sec = trimmed.toLong()
                val ms = sec * 1000L
                return if (ms > 0L) clampParsedReset(ms) else 0L
            } catch (_: NumberFormatException) {
            }
            try {
                val parsed = RFC_DATE_FMT.get()?.parse(trimmed)
                if (parsed != null) {
                    val delta = parsed.time - nowMs
                    if (delta > 0L) {
                        return clampParsedReset(delta)
                    }
                }
            } catch (_: Exception) {
            }
            return 0L
        }

        private fun containsAny(haystack: String?, vararg needles: String?): Boolean {
            if (haystack.isNullOrEmpty()) {
                return false
            }
            for (needle in needles) {
                if (needle != null && haystack.contains(needle)) {
                    return true
                }
            }
            return false
        }

        private fun extractShortError(body: String?): String {
            if (body == null) {
                return ""
            }
            val trimmed = body.trim()
            if (trimmed.isEmpty()) {
                return ""
            }
            var extracted = extractJsonStringField(trimmed, "message")
            if (extracted.isEmpty()) {
                extracted = extractJsonStringField(trimmed, "detail")
            }
            val src = if (extracted.isNotEmpty()) extracted else trimmed
            val clean = WHITESPACE_PATTERN.matcher(src).replaceAll(" ")
            return if (clean.length > 140) clean.substring(0, 140) + "..." else clean
        }

        private fun extractJsonStringField(json: String, field: String): String {
            val needle = "\"$field\""
            val idx = json.indexOf(needle)
            if (idx < 0) {
                return ""
            }
            val colon = json.indexOf(':', idx + needle.length)
            if (colon < 0) {
                return ""
            }
            val startQuote = json.indexOf('"', colon + 1)
            if (startQuote < 0) {
                return ""
            }
            val sb = StringBuilder()
            var escaped = false
            for (i in (startQuote + 1) until json.length) {
                val c = json[i]
                if (escaped) {
                    sb.append(c)
                    escaped = false
                } else if (c == '\\') {
                    escaped = true
                } else if (c == '"') {
                    break
                } else {
                    sb.append(c)
                }
            }
            return sb.toString().trim()
        }

        private fun formatReason(statusCode: Int, label: String, preview: String?): String {
            if (preview.isNullOrEmpty()) {
                return "HTTP $statusCode ($label)"
            }
            return "HTTP $statusCode ($label): $preview"
        }
    }
}

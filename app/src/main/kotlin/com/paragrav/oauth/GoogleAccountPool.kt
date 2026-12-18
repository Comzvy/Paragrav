package com.paragrav.oauth

import org.json.JSONArray
import org.json.JSONObject
import java.nio.charset.StandardCharsets
import java.security.MessageDigest
import java.text.SimpleDateFormat
import java.util.LinkedList
import java.util.Locale
import java.util.TimeZone
import java.util.regex.Pattern

/**
 * Pure-JVM multi-account Google OAuth pool model, cooldown calculator,
 * failover candidate selector, and OAuth prompt/log helpers.
 *
 * Core logic methods avoid instantiating `org.json.*` so they can be
 * unit-tested directly on a standard JVM against `tools/android.jar` stubs.
 */
object GoogleAccountPool {

    const val SCHEMA_VERSION = 1
    const val DEFAULT_COOLDOWN_SECONDS = 1800
    const val MIN_COOLDOWN_SECONDS = 60
    const val MAX_COOLDOWN_SECONDS = 86400
    const val MAX_RESET_COOLDOWN_SECONDS = 7 * 86400
    const val MIN_SWITCH_INTERVAL_MS = 15_000L
    const val MAX_SWITCH_EVENTS = 15

    const val STATUS_HEALTHY = "healthy"
    const val STATUS_EXHAUSTED = "exhausted"
    const val STATUS_AUTH_ERROR = "auth_error"

    private const val MIN_COMPUTED_COOLDOWN_MS = 30_000L
    private const val RESET_BUFFER_MS = 10_000L
    private val HEX_CHARS = "0123456789abcdef".toCharArray()
    private val UTC_TIME_ZONE: TimeZone = TimeZone.getTimeZone("UTC")

    private val ISO_DATE_PATTERNS = arrayOf(
        "yyyy-MM-dd'T'HH:mm:ss.SSS'Z'",
        "yyyy-MM-dd'T'HH:mm:ss'Z'",
        "yyyy-MM-dd'T'HH:mm:ss.SSSZ",
        "yyyy-MM-dd'T'HH:mm:ssZ",
    )

    // API 24-safe ThreadLocal<Array<SimpleDateFormat>> avoiding per-call formatter/TimeZone allocs.
    private val ISO_DATE_FORMATS = object : ThreadLocal<Array<SimpleDateFormat>>() {
        override fun initialValue(): Array<SimpleDateFormat> {
            return Array(ISO_DATE_PATTERNS.size) { i ->
                SimpleDateFormat(ISO_DATE_PATTERNS[i], Locale.US).apply {
                    isLenient = false
                    timeZone = UTC_TIME_ZONE
                }
            }
        }
    }

    private val ISO_TS_PATTERN: Pattern = Pattern.compile(
        "(\\d{4}-\\d{2}-\\d{2}T\\d{2}:\\d{2}:\\d{2}(?:\\.\\d+)?(?:Z|[+-]\\d{2}:?\\d{2}))",
    )
    private val THINKING_EFFORT_SUFFIX: Pattern = Pattern.compile(
        "\\s*\\((?:xhigh|high|medium|low|thinking|minimal|fast|default)\\)\\s*$",
        Pattern.CASE_INSENSITIVE,
    )

    class ModelQuota {
        @JvmField var label: String = ""
        @JvmField var family: String = "other"
        @JvmField var remainingPercent: Int = -1
        @JvmField var resetTimeMs: Long = 0L
        @JvmField var disabled: Boolean = false

        constructor()

        constructor(label: String?, family: String?, remainingPercent: Int, resetTimeMs: Long, disabled: Boolean) {
            this.label = nonNull(label).trim()
            this.family = if (family != null && family.trim().isNotEmpty()) {
                family.trim().lowercase(Locale.US)
            } else {
                detectModelFamily(this.label)
            }
            this.remainingPercent = remainingPercent
            this.resetTimeMs = resetTimeMs
            this.disabled = disabled
        }

        fun copy(): ModelQuota = ModelQuota(label, family, remainingPercent, resetTimeMs, disabled)
    }

    class AccountEntry {
        @JvmField var id: String = ""
        @JvmField var email: String = ""
        @JvmField var displayName: String = ""
        @JvmField var planName: String = ""
        @JvmField var quotaSummary: String = ""
        @JvmField var tokenJson: String = ""
        @JvmField var enabled: Boolean = true
        @JvmField var priority: Int = 0
        @JvmField var status: String = STATUS_HEALTHY
        @JvmField var cooldownUntilMs: Long = 0L
        @JvmField var exhaustedModel: String = ""
        @JvmField var lastError: String = ""
        @JvmField var addedAtMs: Long = 0L
        @JvmField var lastUsedAtMs: Long = 0L
        @JvmField var quotaUpdatedAtMs: Long = 0L
        @JvmField val quotaModels: MutableList<ModelQuota> = ArrayList()

        fun copy(): AccountEntry {
            val c = AccountEntry()
            c.id = id
            c.email = email
            c.displayName = displayName
            c.planName = planName
            c.quotaSummary = quotaSummary
            c.tokenJson = tokenJson
            c.enabled = enabled
            c.priority = priority
            c.status = status
            c.cooldownUntilMs = cooldownUntilMs
            c.exhaustedModel = exhaustedModel
            c.lastError = lastError
            c.addedAtMs = addedAtMs
            c.lastUsedAtMs = lastUsedAtMs
            c.quotaUpdatedAtMs = quotaUpdatedAtMs
            for (m in quotaModels) {
                c.quotaModels.add(m.copy())
            }
            return c
        }
    }

    class SwitchEvent {
        @JvmField var timestampMs: Long = 0L
        @JvmField var fromId: String = ""
        @JvmField var fromEmail: String = ""
        @JvmField var toId: String = ""
        @JvmField var toEmail: String = ""
        @JvmField var reason: String = ""
        @JvmField var automatic: Boolean = false

        constructor()

        constructor(
            timestampMs: Long,
            fromId: String?,
            fromEmail: String?,
            toId: String?,
            toEmail: String?,
            reason: String?,
            automatic: Boolean,
        ) {
            this.timestampMs = timestampMs
            this.fromId = nonNull(fromId)
            this.fromEmail = nonNull(fromEmail)
            this.toId = nonNull(toId)
            this.toEmail = nonNull(toEmail)
            this.reason = nonNull(reason)
            this.automatic = automatic
        }
    }

    class PoolState {
        @JvmField var schemaVersion: Int = SCHEMA_VERSION
        @JvmField var autoSwitchEnabled: Boolean = true
        @JvmField var defaultCooldownSeconds: Int = DEFAULT_COOLDOWN_SECONDS
        @JvmField var activeAccountId: String = ""
        @JvmField var pendingAddAccount: Boolean = false
        @JvmField var previousAccountId: String = ""
        @JvmField var lastAutoSwitchAtMs: Long = 0L
        @JvmField val accounts: MutableList<AccountEntry> = ArrayList()
        @JvmField val recentSwitches: LinkedList<SwitchEvent> = LinkedList()
    }

    class SyncDiskTokenResult(
        @JvmField val changed: Boolean,
        @JvmField val completedPendingAdd: Boolean,
        @JvmField val entry: AccountEntry?,
        @JvmField val activeChanged: Boolean,
    )

    /**
     * Returns true when `rawJson` is a non-empty JSON object containing a
     * non-null `"token"` object with a non-empty `"access_token"`
     * or `"refresh_token"`.
     */
    @JvmStatic
    fun isValidTokenJson(rawJson: String?): Boolean {
        if (rawJson == null) {
            return false
        }
        val t = rawJson.trim()
        if (t.isEmpty() || !t.startsWith("{")) {
            return false
        }
        val tokenKey = findJsonKey(t, "token", 0)
        if (tokenKey < 0) {
            return false
        }
        val colon = t.indexOf(':', tokenKey + 7)
        if (colon < 0) {
            return false
        }
        val valStart = skipWs(t, colon + 1)
        if (valStart >= t.length || t.startsWith("null", valStart)) {
            return false
        }
        if (t[valStart] != '{') {
            return false
        }
        val accessToken = extractJsonStringField(t, "access_token", valStart)
        val refreshToken = extractJsonStringField(t, "refresh_token", valStart)
        return accessToken.isNotEmpty() || refreshToken.isNotEmpty()
    }

    /** Extracts `"id_token_email"` (or `"email"`) from a token JSON blob. */
    @JvmStatic
    fun extractEmailFromTokenJson(rawJson: String?): String {
        if (rawJson == null || rawJson.trim().isEmpty()) {
            return ""
        }
        var email = extractJsonStringField(rawJson, "id_token_email", 0)
        if (email.isEmpty()) {
            email = extractJsonStringField(rawJson, "email", 0)
        }
        return email.trim()
    }

    /** Deterministic account ID derived from lowercased email (or fallback hash). */
    @JvmStatic
    fun makeAccountId(email: String?): String {
        var norm = email?.trim()?.lowercase(Locale.US) ?: ""
        if (norm.isEmpty()) {
            norm = "unknown"
        }
        return "acct_${sha256Hex(norm).substring(0, 12)}"
    }

    /** Extracts the OAuth `refresh_token` from the nested `token` object, or `""` if absent. */
    @JvmStatic
    fun extractRefreshTokenFromTokenJson(rawJson: String?): String {
        if (rawJson == null || rawJson.trim().isEmpty()) {
            return ""
        }
        return try {
            val root = JSONObject(rawJson)
            val tok = root.optJSONObject("token") ?: return ""
            if (tok.isNull("refresh_token")) "" else tok.optString("refresh_token", "").trim()
        } catch (_: Exception) {
            ""
        }
    }

    private fun computeAccountId(email: String, refreshToken: String, rawTokenJson: String): String {
        if (email.isNotEmpty()) {
            return makeAccountId(email)
        }
        if (refreshToken.isNotEmpty()) {
            return makeAccountId("rt:$refreshToken")
        }
        return "acct_${sha256Hex(rawTokenJson.trim()).substring(0, 12)}"
    }

    private fun findMatchingAccount(
        state: PoolState,
        email: String,
        id: String,
        refreshToken: String,
    ): AccountEntry? {
        for (entry in state.accounts) {
            if (email.isNotEmpty() && email.equals(entry.email, ignoreCase = true)) {
                return entry
            }
            if (id == entry.id) {
                return entry
            }
            if (refreshToken.isNotEmpty() &&
                refreshToken == extractRefreshTokenFromTokenJson(entry.tokenJson)
            ) {
                return entry
            }
        }
        return null
    }

    /**
     * Inserts or updates an account in `state` using `rawTokenJson`.
     * Deduplicates by case-insensitive email, stable account id, or `refresh_token`,
     * preserves priority/enabled/metadata, clears [STATUS_AUTH_ERROR], and re-numbers priorities `0..N-1`.
     */
    @JvmStatic
    fun upsertToken(
        state: PoolState?,
        rawTokenJson: String?,
        fallbackEmail: String?,
        nowMs: Long,
        makeActive: Boolean,
    ): AccountEntry? {
        if (state == null || rawTokenJson == null || !isValidTokenJson(rawTokenJson)) {
            return null
        }
        var email = extractEmailFromTokenJson(rawTokenJson)
        if (email.isEmpty() && fallbackEmail != null) {
            email = fallbackEmail.trim()
        }
        val refreshToken = extractRefreshTokenFromTokenJson(rawTokenJson)
        val id = computeAccountId(email, refreshToken, rawTokenJson)

        var target: AccountEntry? = findMatchingAccount(state, email, id, refreshToken)

        if (target == null) {
            target = AccountEntry().apply {
                this.id = id
                this.email = email
                this.enabled = true
                this.priority = state.accounts.size
                this.addedAtMs = nowMs
            }
            state.accounts.add(target)
        } else {
            if (email.isNotEmpty()) {
                target.email = email
            }
            if (target.addedAtMs <= 0L) {
                target.addedAtMs = nowMs
            }
        }

        target.tokenJson = rawTokenJson
        if (STATUS_AUTH_ERROR == target.status) {
            target.status = STATUS_HEALTHY
            target.lastError = ""
            target.cooldownUntilMs = 0L
        }
        if (makeActive || state.activeAccountId.isEmpty()) {
            state.activeAccountId = target.id
            target.lastUsedAtMs = nowMs
        }
        renumberPriorities(state)
        return target
    }

    /**
     * Reconciles the disk `jetski-standalone-oauth-token` JSON into `state`.
     *
     * - Returns `changed = false` when the active account already holds the exact same
     *   token JSON and is not in [STATUS_AUTH_ERROR], avoiding redundant vault rewrites/`fsync`s.
     * - When `preserveActiveOnSeamlessOverride` is true (a seamless account switch is active
     *   in [com.paragrav.ai.CloudCodeHybridProxy]) and `language_server` writes a refreshed token
     *   for its boot-time account rather than `activeAccountId`, updates that boot-time account's
     *   stored token WITHOUT reverting `activeAccountId`.
     */
    @JvmStatic
    fun syncDiskTokenIntoPool(
        state: PoolState?,
        diskToken: String?,
        nowMs: Long,
        preserveActiveOnSeamlessOverride: Boolean,
    ): SyncDiskTokenResult {
        if (state == null || diskToken == null || !isValidTokenJson(diskToken)) {
            return SyncDiskTokenResult(false, false, null, false)
        }
        val wasPending = state.pendingAddAccount
        val prevActiveId = state.activeAccountId
        if (!wasPending && prevActiveId.isNotEmpty()) {
            val active = findById(state, prevActiveId)
            if (active != null &&
                active.tokenJson == diskToken &&
                active.status != STATUS_AUTH_ERROR
            ) {
                return SyncDiskTokenResult(false, false, active, false)
            }
        }

        if (preserveActiveOnSeamlessOverride && !wasPending && prevActiveId.isNotEmpty()) {
            val diskEmail = extractEmailFromTokenJson(diskToken)
            val diskRefreshToken = extractRefreshTokenFromTokenJson(diskToken)
            val diskId = computeAccountId(diskEmail, diskRefreshToken, diskToken)
            val existing = findMatchingAccount(state, diskEmail, diskId, diskRefreshToken)
            val belongsToOtherAccount = if (existing != null) {
                existing.id != prevActiveId
            } else {
                diskId != prevActiveId
            }
            if (belongsToOtherAccount) {
                if (existing != null &&
                    existing.tokenJson == diskToken &&
                    existing.status != STATUS_AUTH_ERROR
                ) {
                    return SyncDiskTokenResult(false, false, existing, false)
                }
                val updated = upsertToken(state, diskToken, "", nowMs, false)
                return SyncDiskTokenResult(updated != null, false, updated, false)
            }
        }

        val entry = upsertToken(state, diskToken, "", nowMs, true)
            ?: return SyncDiskTokenResult(false, false, null, false)
        if (wasPending) {
            state.pendingAddAccount = false
            state.previousAccountId = ""
        }
        return SyncDiskTokenResult(
            changed = true,
            completedPendingAdd = wasPending,
            entry = entry,
            activeChanged = entry.id != prevActiveId,
        )
    }

    /**
     * Pure-JVM structural comparison for quota model snapshots so v2.42.0's 5-second
     * quota auto-refresh avoids redundant disk rewrites/`fsync`s when quota values are unchanged.
     */
    @JvmStatic
    fun areQuotaModelsEqual(a: List<ModelQuota>?, b: List<ModelQuota>?): Boolean {
        val listA = a ?: emptyList()
        val listB = b ?: emptyList()
        if (listA.size != listB.size) {
            return false
        }
        for (i in listA.indices) {
            val ma = listA[i]
            val mb = listB[i]
            if (ma.label != mb.label ||
                ma.family != mb.family ||
                ma.remainingPercent != mb.remainingPercent ||
                ma.resetTimeMs != mb.resetTimeMs ||
                ma.disabled != mb.disabled
            ) {
                return false
            }
        }
        return true
    }

    @JvmStatic
    fun renumberPriorities(state: PoolState?) {
        if (state == null) return
        state.accounts.sortWith(Comparator { a, b -> a.priority.compareTo(b.priority) })
        for (i in state.accounts.indices) {
            state.accounts[i].priority = i
        }
    }

    @JvmStatic
    fun findById(state: PoolState?, accountId: String?): AccountEntry? {
        if (state == null || accountId == null || accountId.trim().isEmpty()) {
            return null
        }
        for (entry in state.accounts) {
            if (accountId == entry.id) {
                return entry
            }
        }
        return null
    }

    /**
     * Resolves the active account for metadata/quota sync, rejecting stale updates
     * whose email belongs to a different account.
     */
    @JvmStatic
    fun resolveActiveMetadataTarget(state: PoolState?, email: String?): AccountEntry? {
        if (state == null) {
            return null
        }
        val active = findById(state, state.activeAccountId) ?: return null
        val trimmed = email?.trim() ?: ""
        if (trimmed.isNotEmpty()) {
            if (active.email.isNotEmpty()) {
                if (!trimmed.equals(active.email, ignoreCase = true)) {
                    return null
                }
            } else {
                for (entry in state.accounts) {
                    if (entry !== active && trimmed.equals(entry.email, ignoreCase = true)) {
                        return null
                    }
                }
            }
        }
        return active
    }

    /**
     * Parses ISO-8601 UTC timestamps or epoch milliseconds.
     * Returns `0L` when invalid or not strictly after `nowMs`.
     */
    @JvmStatic
    fun parseResetTimestampMs(ts: String?, nowMs: Long): Long {
        if (ts == null) {
            return 0L
        }
        val trimmed = ts.trim()
        if (trimmed.isEmpty()) {
            return 0L
        }
        // Numeric epoch seconds or milliseconds
        var allDigits = true
        for (i in trimmed.indices) {
            if (!trimmed[i].isDigit()) {
                allDigits = false
                break
            }
        }
        if (allDigits) {
            return try {
                val num = trimmed.toLong()
                val ms = if (num < 10_000_000_000L) num * 1000L else num
                if (ms > nowMs) ms else 0L
            } catch (_: NumberFormatException) {
                0L
            }
        }

        // Normalize fractional seconds to 3 digits and timezone offsets for ThreadLocal SimpleDateFormat
        val normalized = normalizeIsoTimestamp(trimmed)
        val formats = ISO_DATE_FORMATS.get() ?: return 0L
        for (sdf in formats) {
            try {
                val parsed = sdf.parse(normalized)
                if (parsed != null) {
                    val ms = parsed.time
                    return if (ms > nowMs) ms else 0L
                }
            } catch (_: Exception) {
            }
        }
        return 0L
    }

    private fun normalizeIsoTimestamp(ts: String): String {
        var s = ts.trim()
        // Truncate nanoseconds/microseconds to milliseconds if present
        val dot = s.indexOf('.')
        if (dot >= 0) {
            var tzStart = dot + 1
            while (tzStart < s.length && s[tzStart].isDigit()) {
                tzStart++
            }
            var frac = s.substring(dot + 1, tzStart)
            frac = when {
                frac.length > 3 -> frac.substring(0, 3)
                frac.length == 2 -> "${frac}0"
                frac.length == 1 -> "${frac}00"
                frac.isEmpty() -> "000"
                else -> frac
            }
            s = s.substring(0, dot + 1) + frac + s.substring(tzStart)
        }
        // Convert +07:00 or -05:00 to +0700 / -0500 for Java 'Z' pattern
        val len = s.length
        if (len >= 6) {
            val sign = s[len - 6]
            if ((sign == '+' || sign == '-') && s[len - 3] == ':') {
                s = s.substring(0, len - 3) + s.substring(len - 2)
            }
        }
        return s
    }

    @JvmStatic
    fun clampCooldownSeconds(seconds: Int): Int {
        if (seconds <= 0) {
            return DEFAULT_COOLDOWN_SECONDS
        }
        if (seconds < MIN_COOLDOWN_SECONDS) {
            return MIN_COOLDOWN_SECONDS
        }
        return minOf(seconds, MAX_COOLDOWN_SECONDS)
    }

    /**
     * Computes cooldown expiry timestamp in ms using Google's resetTimestamp (+10s buffer)
     * when valid, otherwise `defaultCooldownSeconds`, clamped to [30s, 7d].
     */
    @JvmStatic
    fun computeCooldownUntilMs(resetTimestamp: String?, defaultCooldownSeconds: Int, nowMs: Long): Long {
        val parsedMs = parseResetTimestampMs(resetTimestamp, nowMs)
        val targetMs = if (parsedMs > nowMs) {
            parsedMs + RESET_BUFFER_MS
        } else {
            val fallbackSec = clampCooldownSeconds(defaultCooldownSeconds).toLong()
            nowMs + (fallbackSec * 1000L)
        }
        val minUntil = nowMs + MIN_COMPUTED_COOLDOWN_MS
        val maxUntil = nowMs + (MAX_RESET_COOLDOWN_SECONDS.toLong() * 1000L)
        if (targetMs < minUntil) {
            return minUntil
        }
        return minOf(targetMs, maxUntil)
    }

    /**
     * Computes account cooldown synced to the nearest (earliest) future AI model
     * reset timestamp on `entry` (or `resetTimestamp`), falling back to
     * `defaultCooldownSeconds` only when no future model reset is known.
     */
    @JvmStatic
    fun computeNearestModelResetMs(
        entry: AccountEntry?,
        resetTimestamp: String?,
        defaultCooldownSeconds: Int,
        nowMs: Long,
    ): Long {
        var earliestMs = parseResetTimestampMs(resetTimestamp, nowMs)
        if (entry != null) {
            for (m in entry.quotaModels) {
                if (m.resetTimeMs > nowMs) {
                    if (earliestMs <= 0L || m.resetTimeMs < earliestMs) {
                        earliestMs = m.resetTimeMs
                    }
                }
            }
        }
        val targetMs = if (earliestMs > nowMs) {
            earliestMs + RESET_BUFFER_MS
        } else {
            nowMs + (clampCooldownSeconds(defaultCooldownSeconds).toLong() * 1000L)
        }
        val minUntil = nowMs + MIN_COMPUTED_COOLDOWN_MS
        val maxUntil = nowMs + (MAX_RESET_COOLDOWN_SECONDS.toLong() * 1000L)
        if (targetMs < minUntil) {
            return minUntil
        }
        return minOf(targetMs, maxUntil)
    }

    /** Returns true while `nowMs < entry.cooldownUntilMs`; auto-recovers expired cooldowns. */
    @JvmStatic
    fun isInCooldown(entry: AccountEntry?, nowMs: Long): Boolean {
        if (entry == null || entry.cooldownUntilMs <= 0L) {
            return false
        }
        if (nowMs >= entry.cooldownUntilMs) {
            entry.cooldownUntilMs = 0L
            entry.exhaustedModel = ""
            if (STATUS_EXHAUSTED == entry.status) {
                entry.status = STATUS_HEALTHY
                entry.lastError = ""
            }
            return false
        }
        return true
    }

    /**
     * Records that the user entered local No-Login BYOK mode: remembers the previously
     * active account so returning to Google can resume it directly without a fresh login,
     * then clears the active account and any pending add-account flag.
     */
    @JvmStatic
    fun markLocalByokEntered(state: PoolState?) {
        if (state == null) {
            return
        }
        val active = state.activeAccountId.trim()
        if (active.isNotEmpty()) {
            state.previousAccountId = active
        }
        state.activeAccountId = ""
        state.pendingAddAccount = false
    }

    /**
     * Selects the saved Google account to resume when switching back from BYOK mode:
     * prefers the active account, then the remembered previous account, then the most
     * recently used enabled account, then any healthy valid account.
     */
    @JvmStatic
    fun selectRestoreAccount(state: PoolState?, nowMs: Long): AccountEntry? {
        if (state == null) {
            return null
        }
        val active = findById(state, state.activeAccountId)
        if (active != null && isValidTokenJson(active.tokenJson)) {
            return active
        }
        val previous = findById(state, state.previousAccountId)
        if (previous != null && isValidTokenJson(previous.tokenJson)) {
            return previous
        }
        var mostRecent: AccountEntry? = null
        for (entry in state.accounts) {
            if (!entry.enabled || !isValidTokenJson(entry.tokenJson)) {
                continue
            }
            if (mostRecent == null || entry.lastUsedAtMs > mostRecent.lastUsedAtMs) {
                mostRecent = entry
            }
        }
        if (mostRecent != null) {
            return mostRecent
        }
        val healthy = selectNextHealthyAccount(state, "", nowMs)
        if (healthy != null) {
            return healthy
        }
        for (entry in state.accounts) {
            if (isValidTokenJson(entry.tokenJson)) {
                return entry
            }
        }
        return null
    }

    /**
     * Selects the highest-priority enabled account with a valid token that is not
     * `excludeAccountId` and not currently in cooldown. Returns `null` if none.
     */
    @JvmStatic
    fun selectNextHealthyAccount(state: PoolState?, excludeAccountId: String?, nowMs: Long): AccountEntry? {
        return selectBestAccountForModel(state, excludeAccountId, "", nowMs)
    }

    @JvmStatic
    fun detectModelFamily(labelOrId: String?): String {
        if (labelOrId == null) {
            return "other"
        }
        val lower = labelOrId.lowercase(Locale.US)
        if (lower.contains("claude")) {
            return "claude"
        }
        if (lower.contains("gemini")) {
            return "gemini"
        }
        return "other"
    }

    @JvmStatic
    fun isModelAvailable(m: ModelQuota?, nowMs: Long): Boolean {
        if (m == null || m.disabled) {
            return false
        }
        if (m.remainingPercent > 0) {
            return true
        }
        return m.remainingPercent == 0 && m.resetTimeMs > 0L && m.resetTimeMs <= nowMs
    }

    @JvmStatic
    fun hasRemainingClaudeQuota(entry: AccountEntry?, nowMs: Long): Boolean {
        if (entry == null || entry.quotaModels.isEmpty()) {
            return false
        }
        for (m in entry.quotaModels) {
            if ("claude" == m.family && isModelAvailable(m, nowMs)) {
                return true
            }
        }
        return false
    }

    @JvmStatic
    fun maxClaudeRemainingPercent(entry: AccountEntry?, nowMs: Long): Int {
        if (entry == null || entry.quotaModels.isEmpty()) {
            return -1
        }
        var best = -1
        var sawClaude = false
        for (m in entry.quotaModels) {
            if ("claude" == m.family) {
                sawClaude = true
                var pct = m.remainingPercent
                if (pct == 0 && m.resetTimeMs > 0L && m.resetTimeMs <= nowMs) {
                    pct = 100
                }
                if (pct > best) {
                    best = pct
                }
            }
        }
        return if (sawClaude) best else -1
    }

    @JvmStatic
    fun hasModelAvailable(entry: AccountEntry?, preferredModelLabel: String?, nowMs: Long): Boolean {
        if (entry == null || preferredModelLabel == null || preferredModelLabel.trim().isEmpty()) {
            return false
        }
        val target = preferredModelLabel.trim().lowercase(Locale.US)
        val targetIsClaude = "claude" == detectModelFamily(preferredModelLabel)
        for (m in entry.quotaModels) {
            if (m.label.isEmpty()) continue
            val lbl = m.label.lowercase(Locale.US)
            var matched = lbl == target || lbl.contains(target) || target.contains(lbl)
            if (!matched && targetIsClaude && "claude" == m.family &&
                (lbl.contains("claude and gpt") || lbl.contains("claude & gpt") || lbl == "claude")
            ) {
                matched = true
            }
            if (matched && isModelAvailable(m, nowMs)) {
                return true
            }
        }
        return false
    }

    @JvmStatic
    fun hasAnyModelAvailable(entry: AccountEntry?, nowMs: Long): Boolean {
        if (entry == null) {
            return false
        }
        if (entry.quotaModels.isEmpty()) {
            return true
        }
        for (m in entry.quotaModels) {
            if (isModelAvailable(m, nowMs)) {
                return true
            }
        }
        return false
    }

    @JvmStatic
    fun stripThinkingEffort(label: String?): String {
        if (label == null) {
            return ""
        }
        val s = label.trim()
        if (s.lowercase(Locale.US).startsWith("orchestrator (")) {
            return "Orchestrator"
        }
        return THINKING_EFFORT_SUFFIX.matcher(s).replaceAll("").trim()
    }

    @JvmStatic
    fun isThirdPartyOrClaude(modelLabel: String?, reason: String?): Boolean {
        val lbl = modelLabel?.lowercase(Locale.US) ?: ""
        val rsn = reason?.lowercase(Locale.US) ?: ""
        return lbl.contains("claude") ||
            rsn.contains("claude") ||
            rsn.contains("third-party") ||
            rsn.contains("third_party") ||
            lbl.contains("third-party") ||
            lbl.contains("third_party")
    }

    @JvmStatic
    fun markModelExhausted(entry: AccountEntry?, modelLabel: String?, cooldownUntilMs: Long) {
        markModelExhausted(entry, modelLabel, "", cooldownUntilMs)
    }

    @JvmStatic
    fun markModelExhausted(
        entry: AccountEntry?,
        modelLabel: String?,
        reason: String?,
        cooldownUntilMs: Long,
    ) {
        if (entry == null) {
            return
        }
        if (isThirdPartyOrClaude(modelLabel, reason)) {
            for (m in entry.quotaModels) {
                if ("claude" == m.family) {
                    m.remainingPercent = 0
                    m.resetTimeMs = cooldownUntilMs
                }
            }
            return
        }
        val baseTarget = stripThinkingEffort(modelLabel).lowercase(Locale.US)
        if (baseTarget.isEmpty()) {
            return
        }
        for (m in entry.quotaModels) {
            if (m.label.isEmpty()) continue
            val baseLbl = stripThinkingEffort(m.label).lowercase(Locale.US)
            if (baseLbl == baseTarget || baseLbl.contains(baseTarget) || baseTarget.contains(baseLbl)) {
                m.remainingPercent = 0
                m.resetTimeMs = cooldownUntilMs
            }
        }
    }

    /**
     * Selects the best healthy backup account, prioritizing one that still has
     * `preferredModelLabel` available, then any account with remaining model quota.
     */
    @JvmStatic
    fun selectBestAccountForModel(
        state: PoolState?,
        excludeAccountId: String?,
        preferredModelLabel: String?,
        nowMs: Long,
    ): AccountEntry? {
        if (state == null || state.accounts.isEmpty()) {
            return null
        }
        val sorted = ArrayList(state.accounts)
        sorted.sortWith(Comparator { a, b -> a.priority.compareTo(b.priority) })

        val healthy = ArrayList<AccountEntry>()
        for (candidate in sorted) {
            if (!candidate.enabled) continue
            if (excludeAccountId != null && excludeAccountId == candidate.id) continue
            if (!isValidTokenJson(candidate.tokenJson)) continue
            if (isInCooldown(candidate, nowMs)) continue
            if (!hasAnyModelAvailable(candidate, nowMs)) continue
            healthy.add(candidate)
        }
        if (healthy.isEmpty()) {
            return null
        }

        if (preferredModelLabel != null && preferredModelLabel.trim().isNotEmpty()) {
            for (candidate in healthy) {
                if (hasModelAvailable(candidate, preferredModelLabel, nowMs)) {
                    return candidate
                }
            }
        }
        for (candidate in healthy) {
            if (hasAnyModelAvailable(candidate, nowMs)) {
                return candidate
            }
        }
        return healthy[0]
    }

    /** Returns the enabled account with the earliest future cooldown expiry, or null. */
    @JvmStatic
    fun findEarliestCooldownAccount(state: PoolState?, nowMs: Long): AccountEntry? {
        if (state == null) {
            return null
        }
        var best: AccountEntry? = null
        for (entry in state.accounts) {
            if (!entry.enabled || !isInCooldown(entry, nowMs)) {
                continue
            }
            if (best == null || entry.cooldownUntilMs < best.cooldownUntilMs) {
                best = entry
            }
        }
        return best
    }

    @JvmStatic
    fun recordSwitchEvent(state: PoolState?, ev: SwitchEvent?) {
        if (state == null || ev == null) {
            return
        }
        state.recentSwitches.addFirst(ev)
        while (state.recentSwitches.size > MAX_SWITCH_EVENTS) {
            state.recentSwitches.removeLast()
        }
    }

    /**
     * Ensures Google OAuth URLs include `prompt=select_account` so adding a
     * second account always shows Google's account picker in Chrome Custom Tabs.
     */
    @JvmStatic
    fun ensureSelectAccountPrompt(url: String?): String {
        if (url == null) {
            return ""
        }
        val trimmed = url.trim()
        if (trimmed.isEmpty()) {
            return url
        }
        val lower = trimmed.lowercase(Locale.US)
        if (!lower.startsWith("https://accounts.google.com/") &&
            !lower.startsWith("http://accounts.google.com/") &&
            !lower.contains("accounts.google.com/o/oauth2")
        ) {
            return trimmed
        }
        if (lower.contains("select_account")) {
            return trimmed
        }

        val hashIdx = trimmed.indexOf('#')
        val base = if (hashIdx >= 0) trimmed.substring(0, hashIdx) else trimmed
        val fragment = if (hashIdx >= 0) trimmed.substring(hashIdx) else ""

        val qIdx = base.indexOf('?')
        if (qIdx < 0) {
            return "$base?prompt=select_account$fragment"
        }
        val path = base.substring(0, qIdx)
        val query = base.substring(qIdx + 1)
        if (query.isEmpty()) {
            return "$path?prompt=select_account$fragment"
        }

        val parts = query.split('&')
        val sb = StringBuilder()
        var replacedPrompt = false
        for (part in parts) {
            if (part.isEmpty()) continue
            if (sb.isNotEmpty()) {
                sb.append('&')
            }
            if (part.startsWith("prompt=")) {
                val value = part.substring("prompt=".length)
                if (value.isEmpty()) {
                    sb.append("prompt=select_account")
                } else {
                    sb.append("prompt=select_account%20").append(value)
                }
                replacedPrompt = true
            } else {
                sb.append(part)
            }
        }
        if (!replacedPrompt) {
            if (sb.isNotEmpty()) {
                sb.append('&')
            }
            sb.append("prompt=select_account")
        }
        return "$path?$sb$fragment"
    }

    /**
     * Detects genuine quota-exhaustion lines in `language_server` stdout/stderr
     * while ignoring internal monitor/diagnostic lines.
     */
    @JvmStatic
    fun isCoreLogQuotaExhaustedLine(line: String?): Boolean {
        if (line == null || line.isEmpty()) {
            return false
        }
        if (line.contains("Monitor ") ||
            line.contains("triggered=") ||
            line.contains("sir_flash") ||
            line.contains("runner.go")
        ) {
            return false
        }
        if (line.contains("QUOTA_EXHAUSTED") || line.contains("MODEL_QUOTA_LIMIT_EXCEEDED")) {
            return true
        }
        val lower = line.lowercase(Locale.US)
        if (lower.contains("third-party quota") ||
            lower.contains("third_party_quota") ||
            lower.contains("quota reached")
        ) {
            return true
        }
        if (line.contains("RESOURCE_EXHAUSTED")) {
            return lower.contains("quota") || lower.contains("credit") || lower.contains("limit")
        }
        return false
    }

    @JvmStatic
    fun extractModelHintFromLogLine(line: String?): String {
        if (line == null || line.isEmpty()) {
            return ""
        }
        val lower = line.lowercase(Locale.US)
        if (lower.contains("third-party") || lower.contains("third_party") || lower.contains("claude")) {
            return "Claude"
        }
        return ""
    }

    @JvmStatic
    fun extractResetTimestampFromLogLine(line: String?): String {
        if (line == null || line.isEmpty()) {
            return ""
        }
        val m = ISO_TS_PATTERN.matcher(line)
        if (m.find()) {
            return m.group(1) ?: ""
        }
        return ""
    }

    @JvmStatic
    fun formatCooldownRemaining(remainingMs: Long): String {
        if (remainingMs <= 0L) {
            return "now"
        }
        val totalMin = maxOf(1L, (remainingMs + 59_999L) / 60_000L)
        val days = totalMin / 1440L
        val hours = (totalMin % 1440L) / 60L
        val mins = totalMin % 60L
        if (days > 0L) {
            return if (hours > 0L) "${days}d ${hours}h" else "${days}d"
        }
        if (hours > 0L) {
            return if (mins > 0L) "${hours}h ${mins}m" else "${hours}h"
        }
        return "${mins}m"
    }

    // -------------------------------------------------------------------------
    // JSON Serialization (Android org.json — vault & safe public projection)
    // -------------------------------------------------------------------------

    @JvmStatic
    fun toVaultJson(state: PoolState): JSONObject {
        val root = JSONObject()
        try {
            root.put("schemaVersion", SCHEMA_VERSION)
            root.put("autoSwitchEnabled", state.autoSwitchEnabled)
            root.put("defaultCooldownSeconds", clampCooldownSeconds(state.defaultCooldownSeconds))
            root.put("activeAccountId", nonNull(state.activeAccountId))
            root.put("pendingAddAccount", state.pendingAddAccount)
            root.put("previousAccountId", nonNull(state.previousAccountId))
            root.put("lastAutoSwitchAtMs", state.lastAutoSwitchAtMs)

            val arr = JSONArray()
            for (e in state.accounts) {
                val o = JSONObject()
                o.put("id", nonNull(e.id))
                o.put("email", nonNull(e.email))
                o.put("displayName", nonNull(e.displayName))
                o.put("planName", nonNull(e.planName))
                o.put("quotaSummary", nonNull(e.quotaSummary))
                o.put("tokenJson", nonNull(e.tokenJson))
                o.put("enabled", e.enabled)
                o.put("priority", e.priority)
                o.put("status", nonNull(e.status).ifEmpty { STATUS_HEALTHY })
                o.put("cooldownUntilMs", e.cooldownUntilMs)
                o.put("exhaustedModel", nonNull(e.exhaustedModel))
                o.put("lastError", nonNull(e.lastError))
                o.put("addedAtMs", e.addedAtMs)
                o.put("lastUsedAtMs", e.lastUsedAtMs)
                o.put("quotaUpdatedAtMs", e.quotaUpdatedAtMs)
                val qmArr = JSONArray()
                for (m in e.quotaModels) {
                    val mo = JSONObject()
                    mo.put("label", nonNull(m.label))
                    mo.put("family", nonNull(m.family))
                    mo.put("remainingPercent", m.remainingPercent)
                    mo.put("resetTimeMs", m.resetTimeMs)
                    mo.put("disabled", m.disabled)
                    qmArr.put(mo)
                }
                o.put("quotaModels", qmArr)
                arr.put(o)
            }
            root.put("accounts", arr)

            val swArr = JSONArray()
            for (ev in state.recentSwitches) {
                val s = JSONObject()
                s.put("timestampMs", ev.timestampMs)
                s.put("fromId", nonNull(ev.fromId))
                s.put("fromEmail", nonNull(ev.fromEmail))
                s.put("toId", nonNull(ev.toId))
                s.put("toEmail", nonNull(ev.toEmail))
                s.put("reason", nonNull(ev.reason))
                s.put("automatic", ev.automatic)
                swArr.put(s)
            }
            root.put("recentSwitches", swArr)
        } catch (_: Exception) {
        }
        return root
    }

    @JvmStatic
    fun fromVaultJson(root: JSONObject?): PoolState {
        val state = PoolState()
        if (root == null) {
            return state
        }
        state.schemaVersion = root.optInt("schemaVersion", SCHEMA_VERSION)
        state.autoSwitchEnabled = root.optBoolean("autoSwitchEnabled", true)
        state.defaultCooldownSeconds = clampCooldownSeconds(
            root.optInt("defaultCooldownSeconds", DEFAULT_COOLDOWN_SECONDS),
        )
        state.activeAccountId = root.optString("activeAccountId", "").trim()
        state.pendingAddAccount = root.optBoolean("pendingAddAccount", false)
        state.previousAccountId = root.optString("previousAccountId", "").trim()
        state.lastAutoSwitchAtMs = root.optLong("lastAutoSwitchAtMs", 0L)

        val arr = root.optJSONArray("accounts")
        if (arr != null) {
            for (i in 0 until arr.length()) {
                val o = arr.optJSONObject(i) ?: continue
                val e = AccountEntry()
                e.id = o.optString("id", "").trim()
                e.email = o.optString("email", "").trim()
                e.displayName = o.optString("displayName", "").trim()
                e.planName = o.optString("planName", "").trim()
                e.quotaSummary = o.optString("quotaSummary", "").trim()
                e.tokenJson = o.optString("tokenJson", "")
                e.enabled = o.optBoolean("enabled", true)
                e.priority = o.optInt("priority", i)
                e.status = o.optString("status", STATUS_HEALTHY).trim().ifEmpty { STATUS_HEALTHY }
                e.cooldownUntilMs = o.optLong("cooldownUntilMs", 0L)
                e.exhaustedModel = o.optString("exhaustedModel", "").trim()
                e.lastError = o.optString("lastError", "").trim()
                e.addedAtMs = o.optLong("addedAtMs", 0L)
                e.lastUsedAtMs = o.optLong("lastUsedAtMs", 0L)
                e.quotaUpdatedAtMs = o.optLong("quotaUpdatedAtMs", 0L)
                val qmArr = o.optJSONArray("quotaModels")
                if (qmArr != null) {
                    for (mIdx in 0 until qmArr.length()) {
                        val mo = qmArr.optJSONObject(mIdx) ?: continue
                        val lbl = mo.optString("label", "").trim()
                        if (lbl.isEmpty()) continue
                        e.quotaModels.add(
                            ModelQuota(
                                lbl,
                                mo.optString("family", ""),
                                mo.optInt("remainingPercent", -1),
                                mo.optLong("resetTimeMs", 0L),
                                mo.optBoolean("disabled", false),
                            ),
                        )
                    }
                }
                if (e.id.isNotEmpty() && isValidTokenJson(e.tokenJson)) {
                    state.accounts.add(e)
                }
            }
        }
        renumberPriorities(state)

        val swArr = root.optJSONArray("recentSwitches")
        if (swArr != null) {
            var i = 0
            while (i < swArr.length() && i < MAX_SWITCH_EVENTS) {
                val s = swArr.optJSONObject(i)
                if (s != null) {
                    state.recentSwitches.addLast(
                        SwitchEvent(
                            s.optLong("timestampMs", 0L),
                            s.optString("fromId", ""),
                            s.optString("fromEmail", ""),
                            s.optString("toId", ""),
                            s.optString("toEmail", ""),
                            s.optString("reason", ""),
                            s.optBoolean("automatic", false),
                        ),
                    )
                }
                i++
            }
        }
        return state
    }

    /**
     * Builds the safe status JSON exposed over `AndroidBridge` to the WebView.
     * Raw OAuth tokens (`tokenJson`) are NEVER included.
     */
    @JvmStatic
    fun toSafePublicJson(
        state: PoolState,
        nowMs: Long,
        hasDiskToken: Boolean,
        byokEnabled: Boolean,
    ): JSONObject {
        val root = JSONObject()
        try {
            root.put("ok", true)
            root.put("nowMs", nowMs)
            root.put("hasDiskToken", hasDiskToken)
            root.put("byokEnabled", byokEnabled)
            root.put("autoSwitchEnabled", state.autoSwitchEnabled)
            root.put("defaultCooldownSeconds", clampCooldownSeconds(state.defaultCooldownSeconds))
            root.put("activeAccountId", nonNull(state.activeAccountId))
            root.put("pendingAddAccount", state.pendingAddAccount)
            root.put("previousAccountId", nonNull(state.previousAccountId))

            val arr = JSONArray()
            for (e in state.accounts) {
                val inCd = isInCooldown(e, nowMs)
                val allExhausted = e.quotaModels.isNotEmpty() && !hasAnyModelAvailable(e, nowMs)
                val remMs = if (inCd) maxOf(0L, e.cooldownUntilMs - nowMs) else 0L
                val o = JSONObject()
                o.put("id", nonNull(e.id))
                o.put("email", nonNull(e.email))
                o.put("displayName", nonNull(e.displayName))
                o.put("planName", nonNull(e.planName))
                o.put("quotaSummary", nonNull(e.quotaSummary))
                o.put("enabled", e.enabled)
                o.put("priority", e.priority)
                o.put("active", e.id == state.activeAccountId)
                o.put("allModelsExhausted", allExhausted)
                o.put(
                    "status",
                    when {
                        inCd || allExhausted -> STATUS_EXHAUSTED
                        STATUS_AUTH_ERROR == e.status -> STATUS_AUTH_ERROR
                        else -> STATUS_HEALTHY
                    },
                )
                o.put("inCooldown", inCd)
                o.put("cooldownUntilMs", if (inCd) e.cooldownUntilMs else 0L)
                o.put("cooldownRemainingMs", remMs)
                o.put("exhaustedModel", if (inCd) nonNull(e.exhaustedModel) else "")
                o.put("lastError", nonNull(e.lastError))
                o.put("addedAtMs", e.addedAtMs)
                o.put("lastUsedAtMs", e.lastUsedAtMs)
                o.put("quotaUpdatedAtMs", e.quotaUpdatedAtMs)
                o.put("claudeHasQuota", hasRemainingClaudeQuota(e, nowMs))
                o.put("claudeMaxPercent", maxClaudeRemainingPercent(e, nowMs))
                val qmArr = JSONArray()
                for (m in e.quotaModels) {
                    var pct = m.remainingPercent
                    var resetMs = m.resetTimeMs
                    if (pct == 0 && resetMs > 0L && resetMs <= nowMs) {
                        pct = 100
                        resetMs = 0L
                    }
                    val mo = JSONObject()
                    mo.put("label", nonNull(m.label))
                    mo.put("family", nonNull(m.family))
                    mo.put("remainingPercent", pct)
                    mo.put("resetTimeMs", resetMs)
                    mo.put("resetRemainingMs", if (resetMs > nowMs) (resetMs - nowMs) else 0L)
                    mo.put("disabled", m.disabled)
                    qmArr.put(mo)
                }
                o.put("quotaModels", qmArr)
                arr.put(o)
            }
            root.put("accounts", arr)

            val swArr = JSONArray()
            for (ev in state.recentSwitches) {
                val s = JSONObject()
                s.put("timestampMs", ev.timestampMs)
                s.put("fromId", nonNull(ev.fromId))
                s.put("fromEmail", nonNull(ev.fromEmail))
                s.put("toId", nonNull(ev.toId))
                s.put("toEmail", nonNull(ev.toEmail))
                s.put("reason", nonNull(ev.reason))
                s.put("automatic", ev.automatic)
                swArr.put(s)
            }
            root.put("recentSwitches", swArr)
        } catch (_: Exception) {
        }
        return root
    }

    // -------------------------------------------------------------------------
    // Lightweight JSON & Hashing Helpers (no org.json dependency)
    // -------------------------------------------------------------------------

    private fun findJsonKey(json: String, key: String, fromIndex: Int): Int {
        val needle = "\"$key\""
        var idx = json.indexOf(needle, fromIndex)
        while (idx >= 0) {
            val after = skipWs(json, idx + needle.length)
            if (after < json.length && json[after] == ':') {
                return idx
            }
            idx = json.indexOf(needle, idx + needle.length)
        }
        return -1
    }

    private fun extractJsonStringField(json: String, field: String, fromIndex: Int): String {
        val keyIdx = findJsonKey(json, field, fromIndex)
        if (keyIdx < 0) {
            return ""
        }
        val colon = json.indexOf(':', keyIdx + field.length + 2)
        if (colon < 0) {
            return ""
        }
        val valStart = skipWs(json, colon + 1)
        if (valStart >= json.length || json[valStart] != '"') {
            return ""
        }
        val sb = StringBuilder()
        var escaped = false
        for (i in (valStart + 1) until json.length) {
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

    private fun skipWs(s: String, start: Int): Int {
        var i = start
        while (i < s.length && s[i].isWhitespace()) {
            i++
        }
        return i
    }

    private fun sha256Hex(input: String): String {
        return try {
            val md = MessageDigest.getInstance("SHA-256")
            val digest = md.digest(input.toByteArray(StandardCharsets.UTF_8))
            val out = CharArray(digest.size * 2)
            for (i in digest.indices) {
                val v = digest[i].toInt() and 0xFF
                out[i * 2] = HEX_CHARS[v ushr 4]
                out[i * 2 + 1] = HEX_CHARS[v and 0x0F]
            }
            String(out)
        } catch (_: Exception) {
            "${java.lang.Integer.toHexString(input.hashCode())}000000000000"
        }
    }

    private fun nonNull(s: String?): String = s ?: ""
}

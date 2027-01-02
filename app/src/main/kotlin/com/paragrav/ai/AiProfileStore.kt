package com.paragrav.ai

import org.json.JSONArray
import org.json.JSONObject
import java.util.ArrayList
import java.util.Collections
import java.util.Locale
import java.util.regex.Pattern

/**
 * Multi-profile BYOK store, v1->v2 config migration, failover candidate ordering,
 * and cross-provider model mapping.
 */
object AiProfileStore {

    const val CURRENT_SCHEMA_VERSION = 2
    const val CAPABILITIES_SCHEMA_VERSION = 2
    const val DEFAULT_COOLDOWN_SECONDS = 300
    const val BYOK_MODEL_PREFIX = "agy-byok::"
    const val AUTO_PROFILE_ID = "auto"
    const val BYOK_EFFORT_MARKER = "::effort="
    const val BYOK_PLACEHOLDER_START = 1500
    const val BYOK_PLACEHOLDER_MAX = 1650
    const val BYOK_ORCHESTRATOR_SLOT = 1650
    const val DEFAULT_MAX_LOCAL_TOOLS = 24
    const val MIN_LOCAL_TOOLS = 4
    const val MAX_LOCAL_TOOLS = 128

    private val CANONICAL_EFFORT_ORDER = arrayOf(
        "none", "minimal", "low", "medium", "high", "xhigh", "max"
    )

    private val PROVIDER_ORDER = arrayOf(
        "gemini", "openrouter", "openai", "chatgpt", "anthropic", "custom_anthropic",
        "deepseek", "groq", "xai", "mistral", "commandcode", "opencode", "custom"
    )

    private val DATE_SUFFIX_PATTERN: Pattern = Pattern.compile("-20\\d{6}$")

    class ProfileSpec(
        id: String?,
        name: String?,
        providerId: String?,
        apiKey: String?,
        baseUrl: String?,
        wireProtocol: String?,
        @JvmField val enabled: Boolean,
        @JvmField val priority: Int,
        @JvmField val hasCustomHeaders: Boolean,
        enabledModelIds: List<String>?,
        allModelIds: List<String>?,
        thinkingModelIds: List<String>?,
        @JvmField val rawJson: JSONObject?
    ) {
        @JvmField val id: String = id ?: ""
        @JvmField val name: String = name ?: ""
        @JvmField val providerId: String = providerId ?: "custom"
        @JvmField val apiKey: String = apiKey?.trim() ?: ""
        @JvmField val baseUrl: String = trimTrailingSlashes(baseUrl)
        @JvmField val wireProtocol: String = normalizeWireProtocol(wireProtocol, this.providerId)
        @JvmField val enabledModelIds: List<String> = enabledModelIds ?: emptyList()
        @JvmField val allModelIds: List<String> = allModelIds ?: emptyList()
        @JvmField val thinkingModelIds: List<String> = thinkingModelIds ?: emptyList()
    }

    @JvmStatic
    fun isKeylessAllowed(providerId: String?): Boolean {
        return "custom" == providerId || "custom_anthropic" == providerId
    }

    @JvmStatic
    fun normalizeWireProtocol(rawProtocol: String?, providerId: String?): String {
        val p = rawProtocol?.trim()?.lowercase(Locale.US) ?: ""
        if ("genai" == p || "gemini" == p) {
            return "genai"
        }
        if ("anthropic" == p || "messages" == p) {
            return "anthropic"
        }
        if ("commandcode" == p || "command-code" == p) {
            return "commandcode"
        }
        if ("openai_responses" == p || "responses" == p) {
            return "openai_responses"
        }
        if ("openai" == p) {
            return "openai"
        }
        if ("commandcode".equals(providerId, ignoreCase = true) ||
            "command-code".equals(providerId, ignoreCase = true)
        ) {
            return "commandcode"
        }
        if ("chatgpt".equals(providerId, ignoreCase = true)) {
            return "openai_responses"
        }
        if ("gemini".equals(providerId, ignoreCase = true)) {
            return "genai"
        }
        if ("anthropic".equals(providerId, ignoreCase = true) ||
            "custom_anthropic".equals(providerId, ignoreCase = true)
        ) {
            return "anthropic"
        }
        return "openai"
    }

    @JvmStatic
    fun isUsableProfile(p: ProfileSpec?): Boolean {
        if (p == null || !p.enabled) {
            return false
        }
        if (p.apiKey.isNotEmpty() || p.hasCustomHeaders) {
            return true
        }
        return isKeylessAllowed(p.providerId) && p.baseUrl.isNotEmpty()
    }

    @JvmStatic
    fun shouldUseNativeGenAiGateway(
        enabledUsable: List<ProfileSpec>?,
        active: ProfileSpec?,
        autoFailover: Boolean,
        multiProviderMode: Boolean
    ): Boolean {
        if (multiProviderMode || active == null || "genai" != active.wireProtocol) {
            return false
        }
        if (!autoFailover) {
            return true
        }
        if (enabledUsable.isNullOrEmpty()) {
            return true
        }
        for (p in enabledUsable) {
            if ("genai" != p.wireProtocol) {
                return false
            }
        }
        return true
    }

    @JvmStatic
    fun buildCandidateChain(
        allProfiles: List<ProfileSpec>?,
        activeProfileId: String?,
        preferredProfileId: String?,
        preferredProviderId: String?,
        autoFailover: Boolean,
        health: AiProfileHealth?,
        nowMs: Long
    ): List<ProfileSpec> {
        val usable = ArrayList<ProfileSpec>()
        if (allProfiles != null) {
            for (p in allProfiles) {
                if (isUsableProfile(p)) {
                    usable.add(p)
                }
            }
        }
        if (usable.isEmpty()) {
            return emptyList()
        }

        usable.sortWith(Comparator { a, b -> a.priority.compareTo(b.priority) })

        val effPreferredId = if (AUTO_PROFILE_ID == preferredProfileId) null else preferredProfileId
        var primary = findById(usable, effPreferredId)
        if (primary == null && !preferredProviderId.isNullOrEmpty()) {
            primary = findFirstByProvider(usable, preferredProviderId)
        }
        if (primary == null) {
            primary = findById(usable, activeProfileId)
        }
        if (primary == null) {
            primary = usable[0]
        }

        if (!autoFailover) {
            if (health != null && health.isHardBlocked(primary.id, nowMs)) {
                return emptyList()
            }
            return Collections.singletonList(primary)
        }

        val chain = ArrayList<ProfileSpec>(usable.size)
        val addedIds = LinkedHashSet<String>(usable.size * 2)

        val primaryHardBlocked = health != null && health.isHardBlocked(primary.id, nowMs)
        val primaryInCooldown = health != null && health.isInCooldown(primary.id, nowMs)
        if (!primaryHardBlocked && !primaryInCooldown) {
            chain.add(primary)
            addedIds.add(primary.id)
        }

        // Same-provider healthy backups first (strictly excluding hard-blocked profiles)
        for (p in usable) {
            if (addedIds.contains(p.id)) continue
            if (p.providerId.equals(primary.providerId, ignoreCase = true) &&
                (health == null || (!health.isHardBlocked(p.id, nowMs) && !health.isInCooldown(p.id, nowMs)))
            ) {
                chain.add(p)
                addedIds.add(p.id)
            }
        }

        // Cross-provider healthy backups next (strictly excluding hard-blocked profiles)
        for (p in usable) {
            if (addedIds.contains(p.id)) continue
            if (health == null || (!health.isHardBlocked(p.id, nowMs) && !health.isInCooldown(p.id, nowMs))) {
                chain.add(p)
                addedIds.add(p.id)
            }
        }

        // Last-resort recovery: ONLY transient cooled-down profiles (NEVER hard-blocked exhausted/auth-error keys)
        val transientCooled = ArrayList<ProfileSpec>()
        for (p in usable) {
            if (addedIds.contains(p.id)) continue
            if (health != null && health.isHardBlocked(p.id, nowMs)) {
                continue
            }
            transientCooled.add(p)
        }
        transientCooled.sortWith(Comparator { a, b ->
            val ca = health?.getCooldownUntilMs(a.id) ?: 0L
            val cb = health?.getCooldownUntilMs(b.id) ?: 0L
            val cmp = ca.compareTo(cb)
            if (cmp != 0) cmp else a.priority.compareTo(b.priority)
        })
        for (p in transientCooled) {
            chain.add(p)
            addedIds.add(p.id)
        }

        return chain
    }

    /**
     * Picks the active profile if usable and not hard-blocked, otherwise the highest-priority
     * healthy usable profile. Falls back to active/first usable only when all profiles are blocked.
     */
    @JvmStatic
    fun selectFirstHealthyProfile(
        usable: List<ProfileSpec>?,
        activeProfileId: String?,
        health: AiProfileHealth?,
        nowMs: Long
    ): ProfileSpec? {
        if (usable.isNullOrEmpty()) {
            return null
        }
        val sorted = ArrayList(usable)
        sorted.sortWith(Comparator { a, b -> a.priority.compareTo(b.priority) })
        val active = findById(sorted, activeProfileId)
        if (active != null && (health == null || !health.isHardBlocked(active.id, nowMs))) {
            return active
        }
        for (p in sorted) {
            if (health == null || !health.isHardBlocked(p.id, nowMs)) {
                return p
            }
        }
        return active ?: sorted[0]
    }

    @JvmStatic
    fun resolveModelForProfile(
        target: ProfileSpec?,
        requestedModelId: String?,
        originProviderId: String?,
        requestedIsReasoning: Boolean
    ): String {
        if (target == null) {
            return requestedModelId ?: ""
        }
        val req = requestedModelId?.trim() ?: ""

        // 1. Exact case-insensitive match in target's enabled models
        if (req.isNotEmpty()) {
            for (m in target.enabledModelIds) {
                if (m.equals(req, ignoreCase = true)) {
                    return m
                }
            }
            for (m in target.allModelIds) {
                if (m.equals(req, ignoreCase = true)) {
                    return m
                }
            }
        }

        // 2. Normalized vendor/date-suffix match (exact normalized first, then closest-length substring)
        val reqNorm = normalizeModelKey(req)
        if (reqNorm.isNotEmpty()) {
            for (m in target.enabledModelIds) {
                if (normalizeModelKey(m) == reqNorm) return m
            }
            for (m in target.allModelIds) {
                if (normalizeModelKey(m) == reqNorm) return m
            }
            fun closestSubstring(cands: List<String>): String {
                var best = ""
                var bestDiff = Int.MAX_VALUE
                for (m in cands) {
                    val candNorm = normalizeModelKey(m)
                    if (candNorm.isEmpty()) continue
                    if (candNorm.contains(reqNorm) || reqNorm.contains(candNorm)) {
                        val diff = kotlin.math.abs(candNorm.length - reqNorm.length)
                        if (diff < bestDiff) {
                            bestDiff = diff
                            best = m
                        }
                    }
                }
                return best
            }
            val exactEnabled = closestSubstring(target.enabledModelIds)
            if (exactEnabled.isNotEmpty()) return exactEnabled
            val exactAll = closestSubstring(target.allModelIds)
            if (exactAll.isNotEmpty()) return exactAll
        }

        // 3. Same provider family passthrough
        if (req.isNotEmpty() && originProviderId != null &&
            originProviderId.equals(target.providerId, ignoreCase = true)
        ) {
            return req
        }

        // 4. Cross-provider fallback: prefer reasoning model if requested was reasoning
        if (requestedIsReasoning && target.thinkingModelIds.isNotEmpty()) {
            return target.thinkingModelIds[0]
        }
        if (target.enabledModelIds.isNotEmpty()) {
            return target.enabledModelIds[0]
        }
        if (target.allModelIds.isNotEmpty()) {
            return target.allModelIds[0]
        }
        return req
    }

    private fun hasShortOpenAIReasoningToken(lower: String): Boolean {
        var start = 0
        while (start < lower.length) {
            val pos = lower.indexOf('o', start)
            if (pos < 0) return false
            val prevOk = pos == 0 || !lower[pos - 1].isLetterOrDigit()
            if (prevOk && pos + 1 < lower.length) {
                val d = lower[pos + 1]
                if ((d == '1' || d == '3' || d == '4') &&
                    (pos + 2 == lower.length || !lower[pos + 2].isLetterOrDigit())
                ) {
                    return true
                }
            }
            start = pos + 1
        }
        return false
    }

    @JvmStatic
    fun isReasoningModelId(id: String?): Boolean {
        if (id == null) return false
        val lower = id.trim().lowercase(Locale.US)
        if (lower.contains("-non-reasoning") || lower.contains("non-reasoning") ||
            lower.contains("qwen3-coder") || lower.contains("instruct") ||
            lower.contains("chat-latest") || lower.contains("-image") ||
            lower.contains("-audio") || lower.contains("-tts")
        ) return false
        return hasShortOpenAIReasoningToken(lower) ||
            lower.contains("reasoner") || lower.contains("-r1") || lower.contains("/r1") ||
            lower.contains("qwq") || lower.contains("thinking") ||
            lower.contains("claude-3-7") || lower.contains("claude-sonnet-4") ||
            lower.contains("claude-opus-4") || lower.contains("claude-haiku-4-5") ||
            lower.contains("claude-haiku-4.5") || lower.contains("claude-4") ||
            lower.contains("gemini-2.5") || lower.contains("gemini-3") ||
            lower.contains("grok-3-mini") ||
            lower.contains("gpt-5") || lower.contains("gpt-6") ||
            lower.contains("claude-sonnet-5") || lower.contains("claude-opus-5") ||
            lower.contains("claude-5") || lower.contains("claude-fable") ||
            lower.contains("grok-4") || lower.contains("qwen3") ||
            lower.contains("deepseek-v3.1") || lower.contains("deepseek-v3.2") ||
            lower.contains("deepseek-v4") || lower.contains("kimi-k2.5") ||
            lower.contains("kimi-k3") || lower.contains("glm-4.5") ||
            lower.contains("glm-4.6") || lower.contains("glm-4.7") ||
            lower.contains("glm-5") || lower.contains("minimax-m1") ||
            lower.contains("minimax-m2") || lower.contains("magistral")
    }

    @JvmStatic
    fun stripGenAiKeyQueryParam(rawPath: String?): String {
        if (rawPath.isNullOrEmpty()) {
            return "/"
        }
        val qIdx = rawPath.indexOf('?')
        if (qIdx < 0) {
            return rawPath
        }
        val path = rawPath.substring(0, qIdx)
        val query = rawPath.substring(qIdx + 1)
        if (query.isEmpty()) {
            return path
        }
        val parts = query.split('&')
        val kept = StringBuilder(query.length)
        for (part in parts) {
            if (part.isEmpty()) continue
            if (part.startsWith("key=") || "key" == part) {
                continue
            }
            if (kept.isNotEmpty()) {
                kept.append('&')
            }
            kept.append(part)
        }
        return if (kept.isNotEmpty()) "$path?$kept" else path
    }

    @JvmStatic
    fun extractGenAiModelFromPath(cleanPath: String?): String {
        if (cleanPath == null) {
            return ""
        }
        val idx = cleanPath.indexOf("/models/")
        if (idx < 0) {
            return ""
        }
        var rest = cleanPath.substring(idx + "/models/".length)
        val qIdx = rest.indexOf('?')
        if (qIdx >= 0) {
            rest = rest.substring(0, qIdx)
        }
        val colonIdx = rest.indexOf(':')
        if (colonIdx >= 0) {
            rest = rest.substring(0, colonIdx)
        }
        val slashIdx = rest.indexOf('/')
        if (slashIdx >= 0) {
            rest = rest.substring(0, slashIdx)
        }
        return rest.trim()
    }

    @JvmStatic
    fun rewriteGenAiModelInPath(cleanPath: String?, newModelId: String?): String? {
        if (cleanPath == null || newModelId == null || newModelId.trim().isEmpty()) {
            return cleanPath
        }
        val idx = cleanPath.indexOf("/models/")
        if (idx < 0) {
            return cleanPath
        }
        val modelStart = idx + "/models/".length
        var end = cleanPath.length
        for (i in modelStart until cleanPath.length) {
            val c = cleanPath[i]
            if (c == ':' || c == '?' || c == '/') {
                end = i
                break
            }
        }
        return cleanPath.substring(0, modelStart) + newModelId.trim() + cleanPath.substring(end)
    }

    @JvmStatic
    fun normalizeEffortValue(raw: String?): String {
        if (raw == null) {
            return ""
        }
        val s = raw.trim().lowercase(Locale.US)
        if (s.isEmpty()) {
            return ""
        }
        if ("off" == s || "disabled" == s) {
            return "none"
        }
        if ("extra_high" == s || "extra high" == s || "extra-high" == s) {
            return "xhigh"
        }
        for (c in CANONICAL_EFFORT_ORDER) {
            if (c == s) {
                return c
            }
        }
        return ""
    }

    @JvmStatic
    fun canonicalizeEfforts(rawEfforts: List<String>?): List<String> {
        if (rawEfforts.isNullOrEmpty()) {
            return emptyList()
        }
        val present = LinkedHashSet<String>()
        for (r in rawEfforts) {
            val norm = normalizeEffortValue(r)
            if (norm.isNotEmpty()) {
                present.add(norm)
            }
        }
        if (present.isEmpty()) {
            return emptyList()
        }
        val out = ArrayList<String>(present.size)
        for (c in CANONICAL_EFFORT_ORDER) {
            if (present.contains(c)) {
                out.add(c)
            }
        }
        return out
    }

    @JvmStatic
    fun pickDefaultEffort(canonicalEfforts: List<String>?, apiDefault: String?): String {
        if (canonicalEfforts.isNullOrEmpty()) {
            return ""
        }
        val normDef = normalizeEffortValue(apiDefault)
        if (normDef.isNotEmpty() && canonicalEfforts.contains(normDef)) {
            return normDef
        }
        if (canonicalEfforts.contains("medium")) {
            return "medium"
        }
        if (canonicalEfforts.contains("high")) {
            return "high"
        }
        for (c in canonicalEfforts) {
            if ("none" != c) {
                return c
            }
        }
        return canonicalEfforts[0]
    }

    @JvmStatic
    fun formatEffortDisplayName(effort: String?): String {
        return when (normalizeEffortValue(effort)) {
            "none" -> "Off"
            "minimal" -> "Minimal"
            "low" -> "Low"
            "medium" -> "Medium"
            "high" -> "High"
            "xhigh" -> "Extra High"
            "max" -> "Max"
            else -> ""
        }
    }

    private fun canonicalEffortIndex(normEffort: String): Int {
        for (i in CANONICAL_EFFORT_ORDER.indices) {
            if (CANONICAL_EFFORT_ORDER[i] == normEffort) {
                return i
            }
        }
        return -1
    }

    @JvmStatic
    fun clampEffortForSupported(requestedEffort: String?, supportedEfforts: List<String>?): String {
        val normReq = normalizeEffortValue(requestedEffort)
        if (normReq.isEmpty()) {
            return ""
        }
        if (supportedEfforts == null) {
            return normReq
        }
        if (supportedEfforts.isEmpty()) {
            return ""
        }
        val canonical = canonicalizeEfforts(supportedEfforts)
        if (canonical.isEmpty()) {
            return ""
        }
        if (canonical.contains(normReq)) {
            return normReq
        }
        val reqIdx = canonicalEffortIndex(normReq)
        if (reqIdx < 0) {
            return pickDefaultEffort(canonical, null)
        }
        var best = canonical[0]
        var bestDist = Int.MAX_VALUE
        for (cand in canonical) {
            val candIdx = canonicalEffortIndex(cand)
            val dist = Math.abs(candIdx - reqIdx)
            if (dist < bestDist) {
                bestDist = dist
                best = cand
            }
        }
        return best
    }

    @JvmStatic
    fun makeByokModelKey(profileId: String?, rawModelId: String?): String {
        val pid = profileId?.trim() ?: ""
        val mid = rawModelId?.trim() ?: ""
        return "$BYOK_MODEL_PREFIX$pid::$mid"
    }

    @JvmStatic
    fun makeByokModelKey(profileId: String?, rawModelId: String?, effort: String?): String {
        val base = makeByokModelKey(profileId, rawModelId)
        val eff = normalizeEffortValue(effort)
        return if (eff.isEmpty()) base else "$base$BYOK_EFFORT_MARKER$eff"
    }

    @JvmStatic
    fun parseByokModelEffort(key: String?): String {
        if (key == null || !key.startsWith(BYOK_MODEL_PREFIX)) {
            return ""
        }
        val markerIdx = key.lastIndexOf(BYOK_EFFORT_MARKER)
        if (markerIdx < 0) {
            return ""
        }
        val raw = key.substring(markerIdx + BYOK_EFFORT_MARKER.length)
        return normalizeEffortValue(raw)
    }

    /**
     * Strips a trailing `::effort=<tier>` suffix from any model key (prefixed or bare).
     * Only strips when the trailing segment normalizes to a valid canonical effort.
     */
    @JvmStatic
    fun stripEffortSuffix(modelKey: String?): Pair<String, String> {
        if (modelKey.isNullOrEmpty()) {
            return Pair(modelKey ?: "", "")
        }
        val markerIdx = modelKey.lastIndexOf(BYOK_EFFORT_MARKER)
        if (markerIdx < 0) {
            return Pair(modelKey, "")
        }
        val raw = modelKey.substring(markerIdx + BYOK_EFFORT_MARKER.length)
        val eff = normalizeEffortValue(raw)
        if (eff.isEmpty()) {
            return Pair(modelKey, "")
        }
        return Pair(modelKey.substring(0, markerIdx), eff)
    }

    @JvmStatic
    fun extractCanonicalEfforts(modelJson: JSONObject?): List<String> {
        if (modelJson == null || !modelJson.has("supportedEfforts")) {
            return Collections.emptyList()
        }
        val arr = modelJson.optJSONArray("supportedEfforts")
        if (arr == null || arr.length() == 0) {
            return Collections.emptyList()
        }
        val raw = ArrayList<String>(arr.length())
        for (i in 0 until arr.length()) {
            val s = arr.optString(i, "").trim()
            if (s.isNotEmpty()) raw.add(s)
        }
        return canonicalizeEfforts(raw)
    }

    @JvmStatic
    fun findModelSupportedEfforts(spec: ProfileSpec?, modelId: String?): List<String>? {
        val rawJson = spec?.rawJson ?: return null
        if (modelId.isNullOrEmpty()) return null
        val mArr = rawJson.optJSONArray("models") ?: return null
        for (i in 0 until mArr.length()) {
            val m = mArr.optJSONObject(i)
            if (m != null && modelId.equals(m.optString("modelId", "").trim(), ignoreCase = true)) {
                if (!m.has("supportedEfforts")) {
                    return null
                }
                return extractCanonicalEfforts(m)
            }
        }
        return null
    }

    /**
     * Parses a hybrid BYOK model key `agy-byok::<profileId>::<rawModelId>[::effort=<tier>]`.
     * Returns a 2-element array `[profileId, rawModelId]`, or `null` if invalid.
     */
    @JvmStatic
    fun parseByokModelKey(key: String?): Array<String>? {
        if (key == null || !key.startsWith(BYOK_MODEL_PREFIX)) {
            return null
        }
        var trimmed = key
        val markerIdx = trimmed.lastIndexOf(BYOK_EFFORT_MARKER)
        if (markerIdx >= 0) {
            trimmed = trimmed.substring(0, markerIdx)
        }
        val rest = trimmed.substring(BYOK_MODEL_PREFIX.length)
        val sep = rest.indexOf("::")
        if (sep <= 0 || sep + 2 >= rest.length) {
            return null
        }
        val pid = rest.substring(0, sep).trim()
        val mid = rest.substring(sep + 2).trim()
        if (pid.isEmpty() || mid.isEmpty()) {
            return null
        }
        return arrayOf(pid, mid)
    }

    // -------------------------------------------------------------------------
    // JSON Config Migration & Helpers (Android org.json)
    // -------------------------------------------------------------------------

    @JvmStatic
    fun migrateAndNormalizeConfig(defaults: JSONObject, savedInput: JSONObject?): JSONObject {
        val saved = savedInput ?: JSONObject()
        try {
            if (saved.has("enabled")) {
                defaults.put("enabled", saved.optBoolean("enabled", false))
            }
            val savedActiveProvider = saved.optString(
                "activeProvider",
                defaults.optString("activeProvider", "gemini")
            )
            if (savedActiveProvider.isNotEmpty()) {
                defaults.put("activeProvider", savedActiveProvider)
            }

            val multiMode = if (saved.has("multiProviderMode")) {
                saved.optBoolean("multiProviderMode", false)
            } else {
                "multi" == savedActiveProvider
            }
            defaults.put("multiProviderMode", multiMode)

            val autoFailover = if (saved.has("autoFailover")) {
                saved.optBoolean("autoFailover", true)
            } else {
                true
            }
            defaults.put("autoFailover", autoFailover)

            var cooldownSec = saved.optInt("failoverCooldownSeconds", DEFAULT_COOLDOWN_SECONDS)
            if (cooldownSec < 30) cooldownSec = 30
            if (cooldownSec > 86400) cooldownSec = 86400
            defaults.put("failoverCooldownSeconds", cooldownSec)

            // Merge saved.providers into defaults.providers first (so defaults are preserved)
            val defProviders = defaults.optJSONObject("providers")
            val savedProviders = saved.optJSONObject("providers")
            if (defProviders != null && savedProviders != null) {
                val keys = savedProviders.keys()
                while (keys.hasNext()) {
                    val k = keys.next()
                    val sProv = savedProviders.optJSONObject(k) ?: continue
                    val dProv = defProviders.optJSONObject(k)
                    if (dProv == null) {
                        defProviders.put(k, JSONObject(sProv.toString()))
                        continue
                    }
                    if (sProv.has("apiKey")) {
                        dProv.put("apiKey", sProv.optString("apiKey", ""))
                    }
                    val sBaseUrl = sProv.optString("baseUrl", "").trim()
                    if (sProv.has("baseUrl") && sBaseUrl.isNotEmpty()) {
                        dProv.put("baseUrl", sBaseUrl)
                    }
                    val sProto = sProv.optString("wireProtocol", "").trim()
                    if (sProv.has("wireProtocol") && sProto.isNotEmpty()) {
                        var savedProto = sProto
                        if ("anthropic" == k && "openai" == savedProto &&
                            dProv.optString("baseUrl", "").contains("api.anthropic.com")
                        ) {
                            savedProto = "anthropic"
                        }
                        dProv.put("wireProtocol", savedProto)
                    }
                    val sCh = sProv.optJSONObject("customHeaders")
                    if (sProv.has("customHeaders") && sCh != null) {
                        dProv.put("customHeaders", sCh)
                    }
                    val sModels = sProv.optJSONArray("models")
                    if (sProv.has("models") && sModels != null && sModels.length() > 0) {
                        dProv.put("models", sModels)
                    }
                }
            }

            val savedProfiles = saved.optJSONArray("profiles")
            val normalizedProfiles = JSONArray()
            if (savedProfiles != null && savedProfiles.length() > 0) {
                for (i in 0 until savedProfiles.length()) {
                    val sp = savedProfiles.optJSONObject(i) ?: continue
                    val np = normalizeProfileJson(sp, defProviders, i)
                    normalizedProfiles.put(np)
                }
            } else if (defProviders != null) {
                // Auto-migrate legacy v1 providers into v2 profiles
                val isEnabled = defaults.optBoolean("enabled", false)
                val orderedPids = ArrayList<String>()
                if ("multi" != savedActiveProvider && defProviders.has(savedActiveProvider)) {
                    orderedPids.add(savedActiveProvider)
                }
                for (pid in PROVIDER_ORDER) {
                    if (!orderedPids.contains(pid)) {
                        orderedPids.add(pid)
                    }
                }
                var prio = 0
                for (pid in orderedPids) {
                    val prov = defProviders.optJSONObject(pid) ?: continue
                    val key = prov.optString("apiKey", "").trim()
                    val ch = prov.optJSONObject("customHeaders")
                    val hasCh = ch != null && ch.length() > 0
                    val isActiveCustom = isEnabled &&
                        pid == savedActiveProvider &&
                        isKeylessAllowed(pid) &&
                        prov.optString("baseUrl", "").trim().isNotEmpty()
                    if (key.isEmpty() && !hasCh && !isActiveCustom) {
                        continue
                    }
                    val migrated = JSONObject()
                    migrated.put("id", "migrated_$pid")
                    migrated.put("name", prov.optString("name", pid))
                    migrated.put("providerId", pid)
                    migrated.put("apiKey", key)
                    migrated.put("baseUrl", prov.optString("baseUrl", ""))
                    migrated.put(
                        "wireProtocol",
                        normalizeWireProtocol(prov.optString("wireProtocol", "openai"), pid)
                    )
                    migrated.put("customHeaders", if (ch != null) JSONObject(ch.toString()) else JSONObject())
                    val mArr = prov.optJSONArray("models")
                    migrated.put("models", if (mArr != null) JSONArray(mArr.toString()) else JSONArray())
                    migrated.put("enabled", true)
                    migrated.put("priority", prio++)
                    normalizedProfiles.put(migrated)
                }
            }

            // Re-number priorities cleanly 0..N-1
            for (i in 0 until normalizedProfiles.length()) {
                val p = normalizedProfiles.optJSONObject(i)
                p?.put("priority", i)
            }

            var activeProfileId = saved.optString("activeProfileId", "").trim()
            if (activeProfileId.isEmpty() || findProfileJsonInArray(normalizedProfiles, activeProfileId) == null) {
                activeProfileId = pickFirstEnabledProfileId(normalizedProfiles)
            }
            defaults.put("schemaVersion", CURRENT_SCHEMA_VERSION)
            defaults.put("profiles", normalizedProfiles)
            defaults.put("activeProfileId", activeProfileId)

            syncLegacyProvidersFromProfiles(defaults)
        } catch (_: Exception) {
        }
        return defaults
    }

    @JvmStatic
    fun syncLegacyProvidersFromProfiles(cfg: JSONObject) {
        try {
            val profiles = cfg.optJSONArray("profiles")
            var providers = cfg.optJSONObject("providers")
            if (providers == null) {
                providers = JSONObject()
                cfg.put("providers", providers)
            }
            val activeProfileId = cfg.optString("activeProfileId", "")
            val multiMode = cfg.optBoolean("multiProviderMode", false)

            var activeProf = findProfileJsonInArray(profiles, activeProfileId)
            if (activeProf == null && profiles != null && profiles.length() > 0) {
                activeProf = profiles.optJSONObject(0)
            }
            if (multiMode) {
                cfg.put("activeProvider", "multi")
            } else if (activeProf != null) {
                cfg.put("activeProvider", activeProf.optString("providerId", "gemini"))
            }

            if (profiles == null) return
            // Sync each provider's mirror with either the active profile (if matching) or first enabled profile
            for (i in 0 until profiles.length()) {
                val p = profiles.optJSONObject(i) ?: continue
                val pid = p.optString("providerId", "")
                if (pid.isEmpty()) continue
                val isActive = p === activeProf
                var target = providers.optJSONObject(pid)
                if (target == null) {
                    target = JSONObject()
                    providers.put(pid, target)
                }
                if (isActive || target.optString("apiKey", "").trim().isEmpty()) {
                    target.put("apiKey", p.optString("apiKey", ""))
                    target.put("baseUrl", p.optString("baseUrl", ""))
                    target.put("wireProtocol", p.optString("wireProtocol", "openai"))
                    val ch = p.optJSONObject("customHeaders")
                    target.put("customHeaders", if (ch != null) JSONObject(ch.toString()) else JSONObject())
                    val mArr = p.optJSONArray("models")
                    if (mArr != null && mArr.length() > 0) {
                        target.put("models", JSONArray(mArr.toString()))
                    }
                }
            }
        } catch (_: Exception) {
        }
    }

    @JvmStatic
    fun extractSpecs(cfg: JSONObject?): List<ProfileSpec> {
        val out = ArrayList<ProfileSpec>()
        if (cfg == null) {
            return out
        }
        val profiles = cfg.optJSONArray("profiles") ?: return out
        for (i in 0 until profiles.length()) {
            val p = profiles.optJSONObject(i) ?: continue
            val id = p.optString("id", "prof_$i").trim()
            val providerId = p.optString("providerId", "custom").trim()
            val name = p.optString("name", providerId).trim()
            val apiKey = p.optString("apiKey", "").trim()
            val baseUrl = p.optString("baseUrl", "").trim()
            val wireProto = normalizeWireProtocol(p.optString("wireProtocol", "openai"), providerId)
            val enabled = p.optBoolean("enabled", true)
            val priority = p.optInt("priority", i)
            val ch = p.optJSONObject("customHeaders")
            val hasCh = ch != null && ch.length() > 0

            val enabledModels = ArrayList<String>()
            val allModels = ArrayList<String>()
            val thinkingModels = ArrayList<String>()
            val mArr = p.optJSONArray("models")
            if (mArr != null) {
                for (mIdx in 0 until mArr.length()) {
                    val m = mArr.optJSONObject(mIdx) ?: continue
                    val mid = m.optString("modelId", "").trim()
                    if (mid.isEmpty()) continue
                    allModels.add(mid)
                    if (m.optBoolean("enabled", true)) {
                        enabledModels.add(mid)
                        if (m.optBoolean("supportsThinking", false) || isReasoningModelId(mid)) {
                            thinkingModels.add(mid)
                        }
                    }
                }
            }
            var effectiveRaw = p
            if ("local-huggingface" == id) {
                val missingManaged = !p.has("managedLocalLlm") || !p.optBoolean("managedLocalLlm", false)
                val missingCompact = !p.has("compactLocalPrompt")
                val missingMaxTools = !p.has("maxLocalTools") || p.optInt("maxLocalTools", 0) <= 0
                if (missingManaged || missingCompact || missingMaxTools) {
                    try {
                        val patched = JSONObject(p.toString())
                        if (missingManaged) {
                            patched.put("managedLocalLlm", true)
                        }
                        if (missingCompact) {
                            patched.put("compactLocalPrompt", true)
                        }
                        if (missingMaxTools) {
                            patched.put("maxLocalTools", DEFAULT_MAX_LOCAL_TOOLS)
                        }
                        effectiveRaw = patched
                    } catch (_: Exception) {
                    }
                }
            }
            out.add(
                ProfileSpec(
                    id, name, providerId, apiKey, baseUrl, wireProto,
                    enabled, priority, hasCh, enabledModels, allModels, thinkingModels, effectiveRaw
                )
            )
        }
        return out
    }

    @JvmStatic
    fun findProfileJsonById(cfg: JSONObject?, profileId: String?): JSONObject? {
        if (cfg == null || profileId.isNullOrEmpty()) {
            return null
        }
        return findProfileJsonInArray(cfg.optJSONArray("profiles"), profileId)
    }

    @JvmStatic
    @Throws(Exception::class)
    fun normalizeProfileJson(src: JSONObject, defProviders: JSONObject?, index: Int): JSONObject {
        val out = JSONObject()
        var providerId = src.optString("providerId", "custom").trim()
        if (providerId.isEmpty() || "multi" == providerId) {
            providerId = "custom"
        }
        val defProv = defProviders?.optJSONObject(providerId)

        var id = src.optString("id", "").trim()
        if (id.isEmpty()) {
            id = "prof_${index}_$providerId"
        }
        val defName = defProv?.optString("name", providerId) ?: providerId
        var name = src.optString("name", "").trim()
        if (name.isEmpty()) {
            name = defName
        }
        var baseUrl = src.optString("baseUrl", "").trim()
        if (baseUrl.isEmpty() && defProv != null) {
            baseUrl = defProv.optString("baseUrl", "")
        }
        val rawProto = src.optString(
            "wireProtocol",
            defProv?.optString("wireProtocol", "openai") ?: "openai"
        )
        val wireProto = normalizeWireProtocol(rawProto, providerId)

        val ch = src.optJSONObject("customHeaders")
        var models = src.optJSONArray("models")
        val defModels = defProv?.optJSONArray("models")
        if ((models == null || models.length() == 0) && defModels != null) {
            models = JSONArray(defModels.toString())
        } else if (models != null) {
            models = JSONArray(models.toString())
        }

        out.put("id", id)
        out.put("name", name)
        out.put("providerId", providerId)
        out.put("apiKey", src.optString("apiKey", "").trim())
        out.put("baseUrl", baseUrl)
        out.put("wireProtocol", wireProto)
        out.put("customHeaders", if (ch != null) JSONObject(ch.toString()) else JSONObject())
        out.put("models", models ?: JSONArray())
        out.put("enabled", src.optBoolean("enabled", true))
        out.put("priority", src.optInt("priority", index))
        val isManagedLocalId = "local-huggingface" == id
        if (src.has("managedLocalLlm") || isManagedLocalId) {
            out.put("managedLocalLlm", isManagedLocalId || src.optBoolean("managedLocalLlm", false))
        }
        if (src.has("compactLocalPrompt") || isManagedLocalId) {
            out.put(
                "compactLocalPrompt",
                if (src.has("compactLocalPrompt")) src.optBoolean("compactLocalPrompt", true) else true
            )
        }
        if (src.has("maxLocalTools") || isManagedLocalId) {
            var maxLocalTools = src.optInt("maxLocalTools", DEFAULT_MAX_LOCAL_TOOLS)
            if (maxLocalTools <= 0) {
                maxLocalTools = DEFAULT_MAX_LOCAL_TOOLS
            }
            if (maxLocalTools < MIN_LOCAL_TOOLS) {
                maxLocalTools = MIN_LOCAL_TOOLS
            }
            if (maxLocalTools > MAX_LOCAL_TOOLS) {
                maxLocalTools = MAX_LOCAL_TOOLS
            }
            out.put("maxLocalTools", maxLocalTools)
        }
        if (src.has("capabilitiesSchemaVersion")) {
            val v = src.optInt("capabilitiesSchemaVersion", 0)
            if (v > 0) out.put("capabilitiesSchemaVersion", v)
        }
        if (src.has("disablePromptCaching")) {
            out.put("disablePromptCaching", src.optBoolean("disablePromptCaching", false))
        }
        // Preserve CommandCode & OpenCode multi-account identity metadata across config normalization.
        for (metaKey in ACCOUNT_PROFILE_META_KEYS) {
            if (src.has(metaKey)) {
                val value = src.optString(metaKey, "").trim()
                if (value.isNotEmpty()) out.put(metaKey, value)
            }
        }
        return out
    }

    private val ACCOUNT_PROFILE_META_KEYS = arrayOf(
        "commandCodeEmail",
        "commandCodeUserId",
        "commandCodeUserName",
        "commandCodeKeyName",
        "commandCodeAuthenticatedAt",
        "commandCodePlanId",
        "openCodeEmail",
        "openCodeUserId",
        "openCodeUserName",
        "openCodeKeyName",
        "openCodeAuthenticatedAt",
        "xaiAuthMode",
        "xaiEmail",
        "xaiUserId",
        "xaiUserName",
        "xaiKeyName",
        "xaiAuthenticatedAt",
        "xaiRefreshToken",
        "xaiTokenExpiresAt",
        "xaiOAuthClientId",
        "xaiOAuthClientSecret",
        "xaiOAuthIssuer",
        "xaiOAuthAuthorizeUrl",
        "xaiOAuthTokenUrl",
        "xaiOAuthUserinfoUrl",
        "xaiOAuthScopes",
        "xaiTeamId",
        "xaiManagementKey",
        "chatgptAuthMode",
        "chatgptEmail",
        "chatgptUserId",
        "chatgptUserName",
        "chatgptKeyName",
        "chatgptPlanType",
        "chatgptAuthenticatedAt",
        "chatgptRefreshToken",
        "chatgptTokenExpiresAt",
        "chatgptEarliestRefreshAt",
        "chatgptOAuthClientId",
        "anthropicEmail",
        "anthropicKeyName",
        "anthropicAuthenticatedAt",
        "anthropicOrgId",
    )

    private fun findProfileJsonInArray(arr: JSONArray?, profileId: String?): JSONObject? {
        if (arr == null || profileId.isNullOrEmpty()) {
            return null
        }
        for (i in 0 until arr.length()) {
            val p = arr.optJSONObject(i)
            if (p != null && profileId == p.optString("id", "")) {
                return p
            }
        }
        return null
    }

    private fun pickFirstEnabledProfileId(arr: JSONArray?): String {
        if (arr == null || arr.length() == 0) {
            return ""
        }
        for (i in 0 until arr.length()) {
            val p = arr.optJSONObject(i)
            if (p != null && p.optBoolean("enabled", true)) {
                return p.optString("id", "")
            }
        }
        val first = arr.optJSONObject(0)
        return first?.optString("id", "") ?: ""
    }

    private fun findById(list: List<ProfileSpec>, id: String?): ProfileSpec? {
        if (id.isNullOrEmpty()) {
            return null
        }
        for (p in list) {
            if (id == p.id) {
                return p
            }
        }
        return null
    }

    private fun findFirstByProvider(list: List<ProfileSpec>, providerId: String?): ProfileSpec? {
        if (providerId.isNullOrEmpty()) {
            return null
        }
        for (p in list) {
            if (providerId.equals(p.providerId, ignoreCase = true)) {
                return p
            }
        }
        return null
    }

    private fun normalizeModelKey(modelId: String?): String {
        if (modelId == null) {
            return ""
        }
        var s = modelId.trim().lowercase(Locale.US)
        val slash = s.lastIndexOf('/')
        if (slash >= 0 && slash + 1 < s.length) {
            s = s.substring(slash + 1)
        }
        s = s.replace("-latest", "").replace("-preview", "").replace("-beta", "")
        s = DATE_SUFFIX_PATTERN.matcher(s).replaceFirst("")
        return s
    }

    internal fun trimTrailingSlashes(url: String?): String {
        var s = url?.trim() ?: ""
        while (s.endsWith("/")) {
            s = s.substring(0, s.length - 1)
        }
        return s
    }
}

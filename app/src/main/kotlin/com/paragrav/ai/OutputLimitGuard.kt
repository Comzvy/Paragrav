package com.paragrav.ai

import org.json.JSONArray
import org.json.JSONObject
import java.util.concurrent.ConcurrentHashMap
import java.util.regex.Pattern

/**
 * Centralized outbound max-output-token resolver, live clamp-and-retry parser, and
 * output-limit recovery guidance for Android BYOK/API-key/OAuth and native Google paths.
 * Mirrors `go/internal/byok/output_limit.go`.
 */
object OutputLimitGuard {
    const val DEFAULT_CLOUD_MAX_OUTPUT_TOKENS = 32768
    const val MAX_PUBLISHED_CATALOG_OUTPUT_TOKENS = 32768
    const val DEFAULT_COMMAND_CODE_OUTPUT_TOKENS = 64000
    const val MAX_CLOUD_OUTBOUND_OUTPUT_TOKENS = 65536

    const val OUTPUT_LIMIT_RECOVERY_MARKER = "[Output Limit Recovery]"
    const val OUTPUT_LIMIT_RECOVERY_REMINDER =
        "\n\n[Output Limit Recovery] Your previous response attempt was discarded because combined reasoning and output exceeded the output token limit. Keep reasoning concise and do NOT batch multiple large write_file/edit_file calls in parallel in a single turn. Write or edit at most ONE file per turn (or split a very large file into smaller chunks across turns) so the complete tool call fits within the output limit."

    private val learnedCaps = ConcurrentHashMap<String, Int>()

    private fun capKey(profileId: String?, modelId: String?): String =
        "${(profileId ?: "").trim().lowercase()}::${(modelId ?: "").trim().lowercase()}"

    @JvmStatic
    fun getLearnedCap(profileId: String?, modelId: String?): Int =
        learnedCaps[capKey(profileId, modelId)] ?: 0

    @JvmStatic
    fun recordCap(profileId: String?, modelId: String?, capTokens: Int) {
        if (capTokens < 256) return
        val key = capKey(profileId, modelId)
        learnedCaps.compute(key) { _, prev ->
            if (prev == null || capTokens < prev) capTokens else prev
        }
    }

    @JvmStatic
    fun clearLearnedCapsForTest() {
        learnedCaps.clear()
    }

    private fun basenameLower(modelId: String?): String {
        val m = modelId?.trim()?.lowercase() ?: ""
        val idx = m.lastIndexOf('/')
        return if (idx >= 0) m.substring(idx + 1) else m
    }

    @JvmStatic
    fun knownMaxOutputCap(modelId: String?): Int {
        val m = basenameLower(modelId)
        if (m.isEmpty()) return 0
        return when {
            m == "gpt-4o" || m.startsWith("gpt-4o-") || m == "chatgpt-4o-latest" -> 16384
            m.startsWith("gpt-4-turbo") ||
                m.startsWith("gpt-4-0125") ||
                m.startsWith("gpt-4-1106") ||
                m.startsWith("gpt-4-vision") ||
                m == "gpt-4-0613" ||
                m == "gpt-4" ||
                m.startsWith("gpt-3.5-turbo") -> 4096
            m.startsWith("claude-3-5-") || m.startsWith("claude-3.5-") -> 8192
            m.startsWith("claude-3-opus") ||
                m.startsWith("claude-3-sonnet") ||
                m.startsWith("claude-3-haiku") -> 4096
            m == "claude-opus-4-20250514" ||
                m.startsWith("claude-opus-4-0") ||
                m.startsWith("claude-opus-4-1") -> 32000
            else -> 0
        }
    }

    @JvmStatic
    fun resolveEffectiveOutboundMaxTokens(
        cand: AiProfileStore.ProfileSpec?,
        actualModelId: String?,
        geminiReq: JSONObject?,
        learnedCap: Int
    ): Int {
        val inner = geminiReq?.optJSONObject("request") ?: geminiReq
        var reqMax = 0
        if (inner != null) {
            val gc = inner.optJSONObject("generationConfig") ?: inner.optJSONObject("generation_config")
            if (gc != null) {
                val v = if (gc.has("maxOutputTokens")) gc.optInt("maxOutputTokens", 0) else gc.optInt("max_output_tokens", 0)
                if (v > 0) reqMax = v
            } else {
                val v = if (inner.has("max_completion_tokens")) inner.optInt("max_completion_tokens", 0) else inner.optInt("max_tokens", 0)
                if (v > 0) reqMax = v
            }
        }

        var modelMax = 0
        var modelCtx = 0
        val raw = cand?.rawJson
        if (raw != null) {
            val models = raw.optJSONArray("models")
            if (models != null) {
                val target = actualModelId?.trim()?.lowercase() ?: ""
                for (i in 0 until models.length()) {
                    val m = models.optJSONObject(i) ?: continue
                    if (m.optString("modelId", "").trim().lowercase() == target) {
                        val mt = m.optInt("maxOutputTokens", 0)
                        if (mt > 0) modelMax = mt
                        val ctx = m.optInt("maxTokens", 0)
                        if (ctx > 0) modelCtx = ctx
                        break
                    }
                }
            }
        }

        var desired = maxOf(reqMax, modelMax)
        val proto = cand?.wireProtocol?.trim()?.lowercase() ?: ""
        val floor: Int
        val ceil: Int
        when (proto) {
            "commandcode" -> {
                floor = DEFAULT_COMMAND_CODE_OUTPUT_TOKENS
                ceil = 65536
            }
            "anthropic" -> {
                floor = DEFAULT_CLOUD_MAX_OUTPUT_TOKENS
                ceil = 64000
            }
            "genai" -> {
                floor = DEFAULT_CLOUD_MAX_OUTPUT_TOKENS
                ceil = MAX_CLOUD_OUTBOUND_OUTPUT_TOKENS
            }
            else -> {
                floor = DEFAULT_CLOUD_MAX_OUTPUT_TOKENS
                ceil = MAX_CLOUD_OUTBOUND_OUTPUT_TOKENS
            }
        }
        if (desired < floor) desired = floor
        if (desired > ceil) desired = ceil

        if (modelCtx > 0) {
            val ctxCap = maxOf(4096, modelCtx / 2)
            if (desired > ctxCap) desired = ctxCap
        }
        val knownCap = knownMaxOutputCap(actualModelId)
        if (knownCap > 0 && desired > knownCap) desired = knownCap
        if (learnedCap > 0 && desired > learnedCap) desired = learnedCap
        return desired
    }

    @JvmStatic
    fun currentMaxOutputTokens(proto: String, payload: JSONObject?): Int {
        if (payload == null) return 0
        return when (proto.trim().lowercase()) {
            "commandcode" -> payload.optJSONObject("params")?.optInt("max_tokens", 0) ?: 0
            "openai_responses" -> {
                val v = payload.optInt("max_output_tokens", 0)
                if (v > 0) v else payload.optInt("max_tokens", 0)
            }
            "genai" -> {
                val gc = payload.optJSONObject("generationConfig") ?: payload.optJSONObject("generation_config")
                if (gc == null) 0 else {
                    val v = gc.optInt("maxOutputTokens", 0)
                    if (v > 0) v else gc.optInt("max_output_tokens", 0)
                }
            }
            "anthropic" -> payload.optInt("max_tokens", 0)
            else -> {
                val v = payload.optInt("max_completion_tokens", 0)
                if (v > 0) v else payload.optInt("max_tokens", 0)
            }
        }
    }

    @JvmStatic
    fun applyMaxTokensToPayload(proto: String, payload: JSONObject, newCap: Int): Boolean {
        if (newCap <= 0) return false
        when (proto.trim().lowercase()) {
            "commandcode" -> {
                val params = payload.optJSONObject("params") ?: JSONObject().also { payload.put("params", it) }
                params.put("max_tokens", newCap)
            }
            "openai_responses" -> {
                payload.put("max_output_tokens", newCap)
                payload.remove("max_tokens")
            }
            "genai" -> {
                val cfgKey = if (payload.has("generation_config") && !payload.has("generationConfig")) {
                    "generation_config"
                } else "generationConfig"
                val gc = payload.optJSONObject(cfgKey) ?: JSONObject().also { payload.put(cfgKey, it) }
                if (cfgKey == "generation_config") gc.put("max_output_tokens", newCap)
                else gc.put("maxOutputTokens", newCap)
            }
            "anthropic" -> {
                payload.put("max_tokens", newCap)
                val thinking = payload.optJSONObject("thinking")
                if (thinking != null && thinking.optString("type", "").equals("enabled", ignoreCase = true)) {
                    val budget = thinking.optInt("budget_tokens", 0)
                    if (budget >= newCap) {
                        if (newCap <= 1024) {
                            payload.remove("thinking")
                        } else {
                            val shrink = minOf(4096, newCap / 2)
                            val newBudget = maxOf(1024, newCap - shrink)
                            if (newBudget >= newCap) payload.remove("thinking")
                            else thinking.put("budget_tokens", newBudget)
                        }
                    }
                }
            }
            else -> {
                if (payload.has("max_completion_tokens")) {
                    payload.put("max_completion_tokens", newCap)
                    payload.remove("max_tokens")
                } else {
                    payload.put("max_tokens", newCap)
                    payload.remove("max_completion_tokens")
                }
            }
        }
        return true
    }

    private val MARKERS = arrayOf(
        "max_tokens",
        "max_completion_tokens",
        "max_output_tokens",
        "maxoutputtokens",
        "max output tokens",
        "output token",
        "output_tokens",
        "completion tokens",
        "completion_tokens"
    )
    private val EXCLUDES = arrayOf("required", "unsupported", "unknown parameter")
    private val CUES = arrayOf("too large", "too high", "exceed", "maximum", "greater than", "above", "more than", "out of range")
    private val NUM_RE = Pattern.compile("(?:\\d{1,3}(?:,\\d{3})+|\\d+)")
    private val EXPLICIT_PATTERNS = arrayOf(
        Pattern.compile("(?i)(?:<=|less than or equal to|at most|up to|max(?:imum)?(?:\\s+(?:allowed|value|tokens?|limit|is|of))*\\s*(?:[:=]\\s*)?(?:is\\s+)?)\\s*(\\d{1,3}(?:,\\d{3})+|\\d+)"),
        Pattern.compile("(?i)(?:>|greater than|more than|above|exceed(?:s|ed)?|cannot exceed|must not exceed|higher than)\\s+(\\d{1,3}(?:,\\d{3})+|\\d+)"),
        Pattern.compile("(?i)(?:range|between)\\s*[\\[\\(]?\\s*\\d+\\s*(?:,|and|\\.\\.)\\s*(\\d{1,3}(?:,\\d{3})+|\\d+)\\s*[\\]\\)]?"),
        Pattern.compile("(?i)limit(?:ed)?\\s+to\\s+(\\d{1,3}(?:,\\d{3})+|\\d+)"),
        Pattern.compile("(?i)supports?\\s+(?:up to|at most)\\s+(\\d{1,3}(?:,\\d{3})+|\\d+)"),
        Pattern.compile("(?i)(?:max_tokens|max_completion_tokens|max_output_tokens|maxoutputtokens|max output tokens|output tokens?|completion tokens?)[^0-9]{0,30}(?:is|of|=|:)\\s*(\\d{1,3}(?:,\\d{3})+|\\d+)"),
        Pattern.compile("(?i)remaining context[^0-9]{0,40}(\\d{1,3}(?:,\\d{3})+|\\d+)"),
        Pattern.compile("(?i)context length[^0-9]{0,40}(?:\\([^)]*?(\\d{1,3}(?:,\\d{3})+|\\d+)\\s+in[^)]*\\)|(\\d{1,3}(?:,\\d{3})+|\\d+))")
    )

    private fun parseNum(raw: String?): Int {
        val clean = raw?.trim()?.replace(",", "") ?: return 0
        return clean.toIntOrNull()?.takeIf { it > 0 } ?: 0
    }

    @JvmStatic
    fun isMaxOutputTokensValidationError(status: Int, body: String?): Boolean {
        if (status != 400 && status != 422) return false
        val lower = body?.lowercase() ?: return false
        if (MARKERS.none { lower.contains(it) }) return false
        if (EXCLUDES.any { lower.contains(it) }) return false
        return true
    }

    @JvmStatic
    fun parseMaxOutputTokensLimitError(status: Int, body: String?, currentMax: Int): Int {
        if (!isMaxOutputTokensValidationError(status, body)) return 0
        val lower = body!!.lowercase()
        val cur = if (currentMax > 0) currentMax else MAX_CLOUD_OUTBOUND_OUTPUT_TOKENS

        for (p in EXPLICIT_PATTERNS) {
            val m = p.matcher(lower)
            while (m.find()) {
                for (g in 1..m.groupCount()) {
                    val n = parseNum(m.group(g))
                    if (n >= 256 && n < cur) return n
                }
            }
        }

        if (CUES.none { lower.contains(it) }) return 0

        val numMatcher = NUM_RE.matcher(lower)
        while (numMatcher.find()) {
            val n = parseNum(numMatcher.group())
            if (n >= 256 && n < cur) {
                if (n == 4096 || n == 8192 || n == 16384 || n == 32000 || n == 32768 || n == 64000 || n == 65536 || n < cur / 2) {
                    return n
                }
            }
        }

        if (cur > 4096) {
            for (tier in intArrayOf(32768, 16384, 8192, 4096)) {
                if (tier < cur) return tier
            }
        }
        return 0
    }

    private val RETRIES_RE = Pattern.compile("(?i)retries remaining:\\s*(\\d+)")

    @JvmStatic
    fun detectOutputTokenLimitRetry(cloudCodeReq: JSONObject?): Pair<Boolean, Int> {
        if (cloudCodeReq == null) return Pair(false, -1)
        val inner = cloudCodeReq.optJSONObject("request") ?: cloudCodeReq
        val contents = inner.optJSONArray("contents") ?: return Pair(false, -1)
        for (i in contents.length() - 1 downTo 0) {
            val turn = contents.optJSONObject(i) ?: continue
            val role = turn.optString("role", "").trim().lowercase()
            if (role == "model") break
            val parts = turn.optJSONArray("parts") ?: continue
            for (j in 0 until parts.length()) {
                val part = parts.optJSONObject(j) ?: continue
                val txt = part.optString("text", "").lowercase()
                if (txt.isEmpty()) continue
                if (txt.contains("exceeded the output token limit") ||
                    txt.contains("please keep your reasoning and response shorter")
                ) {
                    var remaining = -1
                    val m = RETRIES_RE.matcher(txt)
                    if (m.find()) remaining = m.group(1).toIntOrNull() ?: -1
                    return Pair(true, remaining)
                }
            }
        }
        return Pair(false, -1)
    }

    @JvmStatic
    fun stepDownEffortForOutputRetry(
        effort: String?,
        retriesRemaining: Int,
        supported: List<String>?
    ): String {
        val norm = AiProfileStore.normalizeEffortValue(effort ?: "")
        if (norm.isEmpty() || norm == "none") return norm

        val supportedList = ArrayList<String>()
        if (supported != null) {
            for (raw in supported) {
                val s = AiProfileStore.normalizeEffortValue(raw)
                if (s.isNotEmpty() && !supportedList.contains(s)) supportedList.add(s)
            }
        }
        val hasSupported = supported != null && supportedList.isNotEmpty()
        fun lowestAvailable(): String {
            if (!hasSupported) return "none"
            return supportedList.first()
        }
        fun stepOne(tier: String): String = when (AiProfileStore.normalizeEffortValue(tier)) {
            "max", "xhigh" -> "high"
            "high" -> "medium"
            "medium" -> "low"
            "low" -> if (!hasSupported) "none" else if (supportedList.contains("none")) "none" else lowestAvailable()
            else -> lowestAvailable()
        }

        val rank = mapOf("none" to 0, "minimal" to 1, "low" to 2, "medium" to 3, "high" to 4, "xhigh" to 5, "max" to 6)
        var target = norm
        when {
            retriesRemaining >= 3 -> target = stepOne(norm)
            retriesRemaining == 2 -> {
                if ((rank[norm] ?: 0) > (rank["low"] ?: 2)) {
                    target = if (!hasSupported || supportedList.contains("low")) "low" else lowestAvailable()
                }
            }
            else -> {
                target = if (!hasSupported || supportedList.contains("none")) "none" else lowestAvailable()
            }
        }
        return if (target.isEmpty()) "" else AiProfileStore.clampEffortForSupported(target, supported)
    }

    @JvmStatic
    fun applyOutputLimitRecoveryReminder(cloudCodeReq: JSONObject): JSONObject {
        val outer = JSONObject(cloudCodeReq.toString())
        val target = outer.optJSONObject("request") ?: outer
        val sysKey = if (target.has("system_instruction") && !target.has("systemInstruction")) {
            "system_instruction"
        } else "systemInstruction"
        val sysMap = target.optJSONObject(sysKey)
        if (sysMap == null) {
            target.put(
                sysKey,
                JSONObject().put("parts", JSONArray().put(JSONObject().put("text", OUTPUT_LIMIT_RECOVERY_REMINDER.trim())))
            )
            return outer
        }
        val parts = sysMap.optJSONArray("parts")
        if (parts != null) {
            for (i in 0 until parts.length()) {
                val part = parts.optJSONObject(i) ?: continue
                if (part.optString("text", "").contains(OUTPUT_LIMIT_RECOVERY_MARKER)) {
                    return outer
                }
            }
            for (i in parts.length() - 1 downTo 0) {
                val part = parts.optJSONObject(i) ?: continue
                if (part.has("text") && !part.isNull("text")) {
                    part.put("text", part.optString("text", "") + OUTPUT_LIMIT_RECOVERY_REMINDER)
                    return outer
                }
            }
            parts.put(JSONObject().put("text", OUTPUT_LIMIT_RECOVERY_REMINDER.trim()))
        } else {
            sysMap.put("parts", JSONArray().put(JSONObject().put("text", OUTPUT_LIMIT_RECOVERY_REMINDER.trim())))
        }
        return outer
    }
}

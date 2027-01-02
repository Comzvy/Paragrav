package com.paragrav.ai

import org.json.JSONArray
import org.json.JSONException
import org.json.JSONObject
import org.json.JSONTokener
import java.io.BufferedReader
import java.io.IOException
import java.io.InputStream
import java.io.InputStreamReader
import java.io.OutputStream
import java.nio.charset.StandardCharsets
import java.text.SimpleDateFormat
import java.util.ArrayDeque
import java.util.ArrayList
import java.util.Date
import java.util.HashMap
import java.util.HashSet
import java.util.LinkedHashSet
import java.util.Locale
import java.util.TimeZone
import java.util.TreeMap
import java.util.concurrent.Executors
import java.util.concurrent.ScheduledExecutorService
import java.util.concurrent.ScheduledFuture
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicLong
import java.util.concurrent.atomic.AtomicReference

/**
 * Translates between CloudCode / Gemini `GenerateContentRequest` / `GenerateContentResponse`
 * payloads and OpenAI `/v1/chat/completions`, Anthropic `/v1/messages`, and native GenAI.
 */
object GeminiWireTranslator {

    const val VISION_TOKENS_PER_IMAGE = 258
    private const val MAX_ESTIMATE_DEPTH = 64
    private const val MAX_SCHEMA_DEPTH = 64
    internal const val MAX_STREAM_TOOL_CALLS = 128
    internal const val MAX_TOOL_ARGS_CHARS = 4 * 1024 * 1024
    private const val MAX_FALLBACK_REASONING_CHARS = 64 * 1024
    private const val SSE_READER_BUFFER_CHARS = 16 * 1024

    private val SSE_KEEPALIVE_BYTES = ": keepalive\n\n".toByteArray(StandardCharsets.UTF_8)
    private val SSE_HEADERS_BYTES = (
        "HTTP/1.1 200 OK\r\n" +
            "Content-Type: text/event-stream; charset=utf-8\r\n" +
            "Transfer-Encoding: chunked\r\n" +
            "Cache-Control: no-cache\r\n" +
            "Connection: close\r\n\r\n"
        ).toByteArray(StandardCharsets.UTF_8)

    /** Internal for unit tests; default 12s SSE comment keepalive during slow CPU prefill / tool-call buffering. */
    @Volatile
    @JvmField
    internal var sseKeepaliveIntervalMs: Long = 12_000L

    private val SSE_KEEPALIVE_SCHEDULER: ScheduledExecutorService =
        Executors.newScheduledThreadPool(2) { r ->
            Thread(r, "AgySseKeepalive").apply { isDaemon = true }
        }

    private const val OMITTED_MEDIA_NOTE =
        "[Image omitted: active model does not support image input]"

    private val LOCAL_PRIORITY_TOOL_KEYS = arrayOf(
        "read_file", "write_file", "edit_file", "run_command",
        "grep", "search", "find", "list", "view", "replace", "command"
    )

    private val LOCAL_COMPACT_STRIP_TAGS = arrayOf(
        "skills",
        "featured_plugins",
        "slash_commands",
        "artifacts",
        "conversation_transcript",
        "subagents",
        "messaging",
        "mcp_servers"
    )

    private const val LOCAL_TRUNCATION_MARKER = "\n[... truncated for local context ...]"
    private const val LOCAL_BASE_TEMPLATE_TOKENS = 48
    private const val LOCAL_PER_MESSAGE_OVERHEAD_TOKENS = 12
    private const val LOCAL_PER_TOOL_OVERHEAD_TOKENS = 28
    private const val LOCAL_TAIL_TRUNCATION_MARKER =
        "\n[... earlier context truncated for local context ...]\n"

    /**
     * Reads a string property while treating explicit JSON `null` (and missing keys)
     * as empty string rather than Android `org.json`'s literal `"null"`.
     */
    private fun optNonNullString(obj: JSONObject?, key: String): String {
        return if (obj == null || obj.isNull(key)) "" else obj.optString(key, "")
    }

    private fun optFiniteDouble(obj: JSONObject?, vararg keys: String): Double? {
        if (obj == null) return null
        for (k in keys) {
            if (obj.has(k) && !obj.isNull(k)) {
                val d = obj.optDouble(k, Double.NaN)
                if (d.isFinite()) return d
            }
        }
        return null
    }

    private fun optPositiveInt(obj: JSONObject?, vararg keys: String): Int {
        if (obj == null) return 0
        for (k in keys) {
            if (obj.has(k) && !obj.isNull(k)) {
                val n = obj.optInt(k, 0)
                if (n > 0) return n
            }
        }
        return 0
    }

    /**
     * Estimates prompt tokens for an outbound Gemini, OpenAI, or Anthropic request JSON,
     * excluding raw base64 image payloads (`inlineData`, `image_url`, Anthropic
     * base64 `source`) and charging a flat [VISION_TOKENS_PER_IMAGE] per image.
     */
    @JvmStatic
    fun estimatePromptTokens(payload: JSONObject?): Int {
        if (payload == null) {
            return 0
        }
        val stats = LongArray(3) // [0] = textChars, [1] = imageCount, [2] = denseChars
        accumulatePromptEstimate(payload, null, 0, stats)
        var textTokens = if (stats[0] > 0L) maxOf(1L, (stats[0] + 3L) / 4L) else 0L
        if (stats[0] > 0L && stats[2] > 0L) {
            val denseRatio = stats[2].toDouble() / stats[0].toDouble()
            if (denseRatio > 0.12) {
                val factor = 1.0 + minOf(0.35, (denseRatio - 0.12) * 0.5)
                val adj = kotlin.math.round(textTokens.toDouble() * factor).toLong()
                if (adj > textTokens) {
                    textTokens = adj
                }
            }
        }
        val total = textTokens + stats[1] * VISION_TOKENS_PER_IMAGE.toLong()
        if (total <= 0L) {
            return 1
        }
        return minOf(Int.MAX_VALUE.toLong(), total).toInt()
    }

    private fun accumulatePromptEstimate(node: Any?, parentKey: String?, depth: Int, stats: LongArray) {
        if (node == null || node === JSONObject.NULL || depth > MAX_ESTIMATE_DEPTH) {
            return
        }
        if (node is JSONObject) {
            if ("inlineData" == parentKey || "inline_data" == parentKey) {
                if (optNonNullString(node, "data").isNotEmpty()) {
                    stats[1]++
                }
                return
            }
            if ("image_url" == parentKey) {
                if (optNonNullString(node, "url").isNotEmpty()) {
                    stats[1]++
                }
                return
            }
            if ("base64".equals(optNonNullString(node, "type"), ignoreCase = true) &&
                optNonNullString(node, "data").isNotEmpty()
            ) {
                stats[1]++
                return
            }
            val keys = node.keys()
            while (keys.hasNext()) {
                val k = keys.next()
                if ("thoughtSignature" == k || "thought_signature" == k || "signature" == k) {
                    continue
                }
                if (node.optBoolean("thought", false) && "text" == k) {
                    continue
                }
                stats[0] += k.length + 4L
                accumulatePromptEstimate(node.opt(k), k, depth + 1, stats)
            }
            return
        }
        if (node is JSONArray) {
            for (i in 0 until node.length()) {
                accumulatePromptEstimate(node.opt(i), null, depth + 1, stats)
            }
            return
        }
        if (node is String) {
            if ("image_url" == parentKey) {
                if (node.isNotEmpty()) {
                    stats[1]++
                }
                return
            }
            if (node.startsWith("data:") && node.contains(";base64,")) {
                stats[1]++
                return
            }
            stats[0] += node.length + 2L
            if (node.isNotEmpty()) {
                var dense = 0
                for (ch in node) {
                    if (ch.code > 127) {
                        dense += 2
                    } else if (ch in "{}[]()<>\";\\=|&!?`#~^") {
                        dense += 1
                    }
                }
                stats[2] += dense.toLong()
            }
            return
        }
        stats[0] += node.toString().length.toLong()
    }

    private fun hasPositiveUsage(usage: JSONObject?): Boolean {
        if (usage == null) {
            return false
        }
        val prompt = usage.optInt("prompt_tokens", usage.optInt("input_tokens", 0))
        val comp = usage.optInt("completion_tokens", usage.optInt("output_tokens", 0))
        return prompt > 0 || comp > 0
    }

    /**
     * Pure-JVM helper mapping Gemini protobuf SchemaType names (e.g. `"OBJECT"`, `"STRING"`)
     * to standard lowercase JSON Schema types (`"object"`, `"string"`).
     */
    @JvmStatic
    fun normalizeJsonSchemaType(rawType: String?): String {
        if (rawType == null) {
            return ""
        }
        val t = rawType.trim()
        if (t.isEmpty()) {
            return ""
        }
        return when (t.uppercase(Locale.US)) {
            "OBJECT" -> "object"
            "STRING" -> "string"
            "NUMBER" -> "number"
            "INTEGER" -> "integer"
            "BOOLEAN" -> "boolean"
            "ARRAY" -> "array"
            "NULL" -> "null"
            "TYPE_UNSPECIFIED" -> "string"
            else -> t.lowercase(Locale.US)
        }
    }

    /** Recursively normalizes Gemini protobuf JSON Schema nodes for strict OpenAI/llama.cpp validators. */
    @JvmStatic
    fun normalizeSchemaTypes(node: Any?): Any? {
        return normalizeSchemaTypes(node, false, 0)
    }

    private fun normalizeSchemaTypes(node: Any?, isPropertiesMap: Boolean, depth: Int): Any? {
        if (node == null || node === JSONObject.NULL || depth >= MAX_SCHEMA_DEPTH) {
            return node
        }
        try {
            if (node is JSONObject) {
                val dst = JSONObject()
                val keys = node.keys()
                while (keys.hasNext()) {
                    val k = keys.next()
                    val v = node.get(k)
                    if (isPropertiesMap) {
                        dst.put(k, normalizeSchemaTypes(v, false, depth + 1))
                        continue
                    }
                    if ("type" == k && v is String) {
                        val normType = normalizeJsonSchemaType(v)
                        if (node.optBoolean("nullable", false) && normType != "null") {
                            dst.put(k, JSONArray().put(normType).put("null"))
                        } else {
                            dst.put(k, normType)
                        }
                    } else if ("nullable" == k || "propertyOrdering" == k) {
                        // Omit Gemini-specific schema flags when forwarding to strict OpenAI/Anthropic/llama.cpp schemas
                        continue
                    } else if ("format" == k && v is String) {
                        val fmtLower = v.trim().lowercase(Locale.US)
                        if ("enum" == fmtLower || "int32" == fmtLower || "int64" == fmtLower ||
                            "uint32" == fmtLower || "uint64" == fmtLower ||
                            "float" == fmtLower || "double" == fmtLower
                        ) {
                            continue
                        }
                        dst.put(k, v)
                    } else if ("maxItems" == k || "minItems" == k ||
                        "maxLength" == k || "minLength" == k ||
                        "maxProperties" == k || "minProperties" == k
                    ) {
                        val parsedInt = parseNonNegativeInteger(v)
                        if (parsedInt != null) {
                            dst.put(k, parsedInt)
                        }
                    } else if ("minimum" == k || "maximum" == k ||
                        "exclusiveMinimum" == k || "exclusiveMaximum" == k ||
                        "multipleOf" == k
                    ) {
                        val parsedNum = parseFiniteNumber(v)
                        if (parsedNum != null && ("multipleOf" != k || parsedNum.toDouble() > 0.0)) {
                            dst.put(k, parsedNum)
                        }
                    } else if (("properties" == k || "\$defs" == k || "definitions" == k) && v is JSONObject) {
                        dst.put(k, normalizeSchemaTypes(v, true, depth + 1))
                    } else {
                        dst.put(k, normalizeSchemaTypes(v, false, depth + 1))
                    }
                }
                if (!isPropertiesMap) {
                    if (dst.opt("type") == "array" && !dst.has("items")) {
                        dst.put("items", JSONObject())
                    }
                    dropConflictingMaxBound(dst, "minItems", "maxItems")
                    dropConflictingMaxBound(dst, "minLength", "maxLength")
                    dropConflictingMaxBound(dst, "minProperties", "maxProperties")
                }
                return dst
            }
            if (node is JSONArray) {
                val dst = JSONArray()
                for (i in 0 until node.length()) {
                    dst.put(normalizeSchemaTypes(node.get(i), false, depth + 1))
                }
                return dst
            }
        } catch (_: Exception) {
        }
        return node
    }

    private fun dropConflictingMaxBound(obj: JSONObject, minKey: String, maxKey: String) {
        if (obj.has(minKey) && obj.has(maxKey)) {
            val minVal = obj.optLong(minKey, Long.MIN_VALUE)
            val maxVal = obj.optLong(maxKey, Long.MAX_VALUE)
            if (minVal > maxVal) {
                obj.remove(maxKey)
            }
        }
    }

    private fun parseNonNegativeInteger(v: Any?): Long? {
        if (v == null || v === JSONObject.NULL) return null
        if (v is Int || v is Long || v is Short || v is Byte) {
            val n = (v as Number).toLong()
            return if (n >= 0L) n else null
        }
        if (v is Double || v is Float) {
            val d = (v as Number).toDouble()
            if (!d.isFinite() || d < 0.0 || Math.rint(d) != d || d > Long.MAX_VALUE) return null
            return d.toLong()
        }
        if (v is String) {
            val s = v.trim()
            if (s.isEmpty()) return null
            return try {
                val n = s.toLong()
                if (n >= 0L) n else null
            } catch (_: NumberFormatException) {
                try {
                    val d = s.toDouble()
                    if (!d.isFinite() || d < 0.0 || Math.rint(d) != d || d > Long.MAX_VALUE) null else d.toLong()
                } catch (_: NumberFormatException) {
                    null
                }
            }
        }
        return null
    }

    private fun parseFiniteNumber(v: Any?): Number? {
        if (v == null || v === JSONObject.NULL) return null
        if (v is Int || v is Long || v is Short || v is Byte) {
            return (v as Number).toLong()
        }
        if (v is Double || v is Float) {
            val d = (v as Number).toDouble()
            if (!d.isFinite()) return null
            return if (Math.rint(d) == d && d >= Long.MIN_VALUE && d <= Long.MAX_VALUE) {
                d.toLong()
            } else {
                d
            }
        }
        if (v is String) {
            val s = v.trim()
            if (s.isEmpty()) return null
            return try {
                s.toLong()
            } catch (_: NumberFormatException) {
                try {
                    val d = s.toDouble()
                    if (!d.isFinite()) {
                        null
                    } else if (Math.rint(d) == d && d >= Long.MIN_VALUE && d <= Long.MAX_VALUE) {
                        d.toLong()
                    } else {
                        d
                    }
                } catch (_: NumberFormatException) {
                    null
                }
            }
        }
        return null
    }

    private fun extractPartsText(parts: JSONArray?): String {
        if (parts == null) return ""
        val sb = StringBuilder()
        for (i in 0 until parts.length()) {
            val p = parts.optJSONObject(i) ?: continue
            if (p.optBoolean("thought", false)) continue
            val txt = optNonNullString(p, "text")
            if (txt.isNotEmpty()) {
                if (sb.isNotEmpty()) sb.append('\n')
                sb.append(txt)
            }
        }
        return sb.toString()
    }

    private fun sanitizeToolCallId(rawId: String?, fallbackPrefix: String, seq: Int): String {
        val id = rawId?.trim() ?: ""
        if (id.isEmpty()) {
            return "${fallbackPrefix}_$seq"
        }
        val sb = StringBuilder(id.length)
        for (i in 0 until id.length) {
            val c = id[i]
            if (c in 'a'..'z' || c in 'A'..'Z' || c in '0'..'9' || c == '_' || c == '-') {
                sb.append(c)
            } else {
                sb.append('_')
            }
        }
        return if (sb.isEmpty()) "${fallbackPrefix}_$seq" else sb.toString()
    }

    private fun parseClaudeMajorMinor(modelId: String?): Pair<Int, Int>? {
        var m = modelId?.trim()?.lowercase(Locale.US) ?: return null
        val slash = m.lastIndexOf('/')
        if (slash >= 0) m = m.substring(slash + 1)
        if (!m.contains("claude")) return null
        val fields = m.split(Regex("[-._:@]+")).filter { it.isNotEmpty() }
        var seenClaude = false
        var major = 0
        var minor = 0
        var gotMajor = false
        for (tok in fields) {
            if (!seenClaude) {
                if (tok.contains("claude")) seenClaude = true
                continue
            }
            if (tok.all { it in '0'..'9' }) {
                val n = tok.toIntOrNull() ?: continue
                if (!gotMajor) {
                    major = n
                    gotMajor = true
                    continue
                }
                if (tok.length <= 2 && n < 100) {
                    minor = n
                }
                break
            }
        }
        return if (gotMajor) Pair(major, minor) else null
    }

    @JvmStatic
    fun isAnthropicAdaptiveThinkingModel(modelId: String?): Boolean {
        val (major, minor) = parseClaudeMajorMinor(modelId) ?: return false
        return major >= 5 || (major == 4 && minor >= 6)
    }

    @JvmStatic
    fun mapEffortToAnthropicOutputEffort(effort: String?, modelId: String?): String {
        var norm = AiProfileStore.normalizeEffortValue(effort)
        if (norm.isEmpty() || "none" == norm) return ""
        if ("minimal" == norm) norm = "low"
        val (major, minor) = parseClaudeMajorMinor(modelId) ?: Pair(0, 0)
        if (major == 4 && minor == 6 && "xhigh" == norm) return "high"
        return norm
    }

    @JvmStatic
    fun mapEffortToAnthropicBudget(effort: String?, maxTokens: Int): Int {
        val norm = AiProfileStore.normalizeEffortValue(effort)
        if (norm.isEmpty() || "none" == norm) {
            return 0
        }
        var budget = when (norm) {
            "minimal" -> 1024
            "low" -> 2048
            "medium" -> 8192
            "high" -> 16384
            "xhigh" -> 24576
            "max" -> 32768
            else -> return 0
        }
        if (maxTokens > 0) {
            val cap = maxOf(1024, maxTokens - 1024)
            if (budget > cap) {
                budget = cap
            }
        }
        return budget
    }

    @JvmStatic
    fun mapEffortToGeminiLevel(effort: String?): String {
        return when (AiProfileStore.normalizeEffortValue(effort)) {
            "minimal", "low" -> "LOW"
            "medium" -> "MEDIUM"
            "high", "xhigh", "max" -> "HIGH"
            else -> ""
        }
    }

    private fun epochCacheControl(): JSONObject = JSONObject().put("type", "ephemeral")

    private fun shouldCacheAnthropicRequest(profileJson: JSONObject?, modelId: String): Boolean {
        if (profileJson != null && profileJson.optBoolean("disablePromptCaching", false)) {
            return false
        }
        val m = modelId.trim().lowercase(Locale.US)
        if (m.contains("claude-2") || m.contains("claude-instant")) {
            return false
        }
        return true
    }

    private fun shouldCacheOpenRouterAnthropic(providerId: String?, modelId: String, profileJson: JSONObject?): Boolean {
        if (!"openrouter".equals(providerId?.trim(), ignoreCase = true)) {
            return false
        }
        if (profileJson != null && profileJson.optBoolean("disablePromptCaching", false)) {
            return false
        }
        val m = modelId.trim().lowercase(Locale.US)
        return m.startsWith("anthropic/") || m.startsWith("claude-")
    }

    private fun blockSupportsCacheControl(block: JSONObject?): Boolean {
        if (block == null) return false
        return when (optNonNullString(block, "type")) {
            "text", "tool_use", "tool_result", "image", "document" -> true
            else -> false
        }
    }

    private fun attachCacheControlToLastBlock(messages: JSONArray, msgIndex: Int): Boolean {
        if (msgIndex < 0 || msgIndex >= messages.length()) return false
        val msg = messages.optJSONObject(msgIndex) ?: return false
        val blocks = msg.optJSONArray("content") ?: return false
        for (i in blocks.length() - 1 downTo 0) {
            val b = blocks.optJSONObject(i) ?: continue
            if (blockSupportsCacheControl(b)) {
                b.put("cache_control", epochCacheControl())
                return true
            }
        }
        return false
    }

    private fun attachCacheControlToLastOpenRouterTextBlock(messages: JSONArray, msgIndex: Int): Boolean {
        if (msgIndex < 0 || msgIndex >= messages.length()) return false
        val msg = messages.optJSONObject(msgIndex) ?: return false
        val blocks = msg.optJSONArray("content") ?: return false
        for (i in blocks.length() - 1 downTo 0) {
            val b = blocks.optJSONObject(i) ?: continue
            if (optNonNullString(b, "type") == "text") {
                b.put("cache_control", epochCacheControl())
                return true
            }
        }
        return false
    }

    @JvmStatic
    fun isOpenAIReasoningModel(modelId: String?): Boolean {
        var m = modelId?.trim()?.lowercase(Locale.US) ?: return false
        val slash = m.lastIndexOf('/')
        if (slash >= 0) m = m.substring(slash + 1)
        return m == "o1" || m.startsWith("o1-") ||
            m == "o3" || m.startsWith("o3-") ||
            m == "o4" || m.startsWith("o4-") ||
            m == "gpt-5" || m.startsWith("gpt-5-") || m.startsWith("gpt-5.") ||
            m == "gpt-6" || m.startsWith("gpt-6-") || m.startsWith("gpt-6.")
    }

    @JvmStatic
    fun isStrictOpenAIOSeriesModel(modelId: String?): Boolean {
        var m = modelId?.trim()?.lowercase(Locale.US) ?: return false
        val slash = m.lastIndexOf('/')
        if (slash >= 0) m = m.substring(slash + 1)
        return m == "o1" || m.startsWith("o1-") ||
            m == "o3" || m.startsWith("o3-") ||
            m == "o4" || m.startsWith("o4-")
    }

    @JvmStatic
    fun modelRejectsNoneEffort(modelId: String?): Boolean {
        if (isOpenAIReasoningModel(modelId)) return true
        var m = modelId?.trim()?.lowercase(Locale.US) ?: return false
        val slash = m.lastIndexOf('/')
        if (slash >= 0) m = m.substring(slash + 1)
        return m.contains("deepseek-reasoner") || m.contains("deepseek-r1")
    }

    private fun isOpenRouterReasoningReplayModel(modelId: String, providerId: String?): Boolean {
        if ("openrouter".equals(providerId?.trim(), ignoreCase = true)) return true
        var m = modelId.trim().lowercase(Locale.US)
        val slash = m.lastIndexOf('/')
        if (slash >= 0) m = m.substring(slash + 1)
        return m.contains("deepseek") || m.contains("kimi") || m.contains("glm") ||
            m.contains("qwen3") || m.contains("qwq") || m.contains("magistral") ||
            m.contains("k2") || m.contains("thinking")
    }

    private fun mapGeminiToolChoice(genReq: JSONObject): JSONObject? {
        val toolCfg = genReq.optJSONObject("toolConfig") ?: genReq.optJSONObject("tool_config") ?: return null
        val fcc = toolCfg.optJSONObject("functionCallingConfig") ?: toolCfg.optJSONObject("function_calling_config") ?: return null
        return when (optNonNullString(fcc, "mode").trim().uppercase(Locale.US)) {
            "NONE" -> JSONObject().put("type", "none")
            "AUTO" -> JSONObject().put("type", "auto")
            "ANY" -> {
                val allowed = fcc.optJSONArray("allowedFunctionNames")
                    ?: fcc.optJSONArray("allowed_function_names")
                if (allowed != null && allowed.length() == 1) {
                    val onlyFn = allowed.optString(0, "").trim()
                    if (onlyFn.isNotEmpty()) {
                        JSONObject().put("type", "tool").put("name", onlyFn)
                    } else {
                        JSONObject().put("type", "any")
                    }
                } else {
                    JSONObject().put("type", "any")
                }
            }
            else -> null
        }
    }

    // -------------------------------------------------------------------------
    // Gemini -> OpenAI
    // -------------------------------------------------------------------------

    fun geminiToOpenAiRequest(geminiReq: JSONObject, actualModelId: String, stream: Boolean): JSONObject {
        return geminiToOpenAiRequest(geminiReq, actualModelId, null, stream, "", "")
    }

    @JvmStatic
    @Throws(Exception::class)
    fun geminiToOpenAiRequest(
        geminiReq: JSONObject,
        actualModelId: String,
        stream: Boolean,
        reasoningEffort: String?,
        providerId: String?
    ): JSONObject {
        return geminiToOpenAiRequest(geminiReq, actualModelId, null, stream, reasoningEffort, providerId)
    }

    @JvmStatic
    @Throws(Exception::class)
    fun geminiToOpenAiRequest(
        geminiReq: JSONObject,
        actualModelId: String,
        profileJson: JSONObject?,
        stream: Boolean,
        reasoningEffort: String?,
        providerId: String?
    ): JSONObject {
        val out = JSONObject()
        out.put("model", actualModelId)
        out.put("stream", stream)
        if (stream && !"mistral".equals(providerId, ignoreCase = true) &&
            !actualModelId.lowercase(Locale.US).contains("mistral") &&
            !actualModelId.lowercase(Locale.US).contains("codestral") &&
            !actualModelId.lowercase(Locale.US).contains("pixtral")
        ) {
            val streamOpts = JSONObject()
            streamOpts.put("include_usage", true)
            out.put("stream_options", streamOpts)
        }
        val normEffort = AiProfileStore.normalizeEffortValue(reasoningEffort)
        if (normEffort.isNotEmpty()) {
            if (!("none" == normEffort && modelRejectsNoneEffort(actualModelId))) {
                if ("openrouter".equals(providerId, ignoreCase = true)) {
                    out.put("reasoning", JSONObject().put("effort", normEffort))
                } else {
                    out.put("reasoning_effort", normEffort)
                }
            }
        }

        val messages = JSONArray()
        val sysInst = geminiReq.optJSONObject("systemInstruction") ?: geminiReq.optJSONObject("system_instruction")
        if (sysInst != null) {
            val sysText = extractPartsText(sysInst.optJSONArray("parts"))
            if (sysText.isNotEmpty()) {
                val sysMsg = JSONObject()
                sysMsg.put("role", "system")
                sysMsg.put("content", sysText)
                messages.put(sysMsg)
            }
        }

        val canReplayReasoning = !"openai".equals(providerId, ignoreCase = true) &&
            isOpenRouterReasoningReplayModel(actualModelId, providerId)
        val contents = geminiReq.optJSONArray("contents")
        var lastUserTurnIdx = -1
        if (contents != null) {
            for (i in 0 until contents.length()) {
                val t = contents.optJSONObject(i) ?: continue
                val r = t.optString("role", "user").trim().lowercase(Locale.US)
                if ("model" != r && "assistant" != r) {
                    val ps = t.optJSONArray("parts")
                    var hasUserNonTool = false
                    if (ps != null) {
                        for (j in 0 until ps.length()) {
                            val pp = ps.optJSONObject(j) ?: continue
                            if (pp.optJSONObject("functionResponse") == null && pp.optJSONObject("function_response") == null) {
                                hasUserNonTool = true
                                break
                            }
                        }
                    }
                    if (hasUserNonTool) lastUserTurnIdx = i
                }
            }
        }
        val pendingCallIdsByName = HashMap<String, ArrayDeque<String>>()
        val lastSeenCallIdByName = HashMap<String, String>()
        var toolSeq = 0

        if (contents != null) {
            for (i in 0 until contents.length()) {
                val turn = contents.optJSONObject(i) ?: continue
                val role = turn.optString("role", "user").trim().lowercase(Locale.US)
                val parts = turn.optJSONArray("parts") ?: continue
                val inActiveToolLoop = i > lastUserTurnIdx

                if ("model" == role || "assistant" == role) {
                    val textBuf = StringBuilder()
                    val reasoningBuf = StringBuilder()
                    val toolCalls = JSONArray()
                    val toolResponses = JSONArray()
                    for (j in 0 until parts.length()) {
                        val p = parts.optJSONObject(j) ?: continue
                        if (p.optBoolean("thought", false)) {
                            if (canReplayReasoning) {
                                val th = optNonNullString(p, "text")
                                if (th.isNotEmpty()) reasoningBuf.append(th)
                            }
                            continue
                        }
                        if (p.has("text")) {
                            textBuf.append(optNonNullString(p, "text"))
                        }
                        // Some backends (e.g. CloudCode via GOOGLE_GEMINI provider) label the
                        // tool-result turn as "model"; keep it as role:"tool" or the upstream
                        // rejects the payload ("last message must have role=user").
                        val fr = p.optJSONObject("functionResponse") ?: p.optJSONObject("function_response")
                        if (fr != null) {
                            val frName = optNonNullString(fr, "name").trim()
                            var frCallId = optNonNullString(fr, "id").trim()
                            if (frCallId.isEmpty()) {
                                val q = pendingCallIdsByName[frName]
                                val pulled = if (q != null && q.isNotEmpty()) q.pollFirst() else lastSeenCallIdByName[frName]
                                frCallId = sanitizeToolCallId(pulled, "call_$frName", ++toolSeq)
                            } else {
                                frCallId = sanitizeToolCallId(frCallId, "call_$frName", ++toolSeq)
                                pendingCallIdsByName[frName]?.remove(frCallId)
                            }
                            val frResp = fr.opt("response")
                            val tm = JSONObject()
                            tm.put("role", "tool")
                            tm.put("tool_call_id", frCallId)
                            if (frName.isNotEmpty()) tm.put("name", frName)
                            tm.put("content", if (frResp != null && frResp !== JSONObject.NULL) frResp.toString() else "{}")
                            toolResponses.put(tm)
                            continue
                        }
                        val fc = p.optJSONObject("functionCall") ?: p.optJSONObject("function_call")
                        if (fc != null) {
                            val name = optNonNullString(fc, "name").trim()
                            if (name.isEmpty()) continue
                            val callId = sanitizeToolCallId(optNonNullString(fc, "id"), "call_$name", ++toolSeq)
                            pendingCallIdsByName.getOrPut(name) { ArrayDeque() }.addLast(callId)
                            lastSeenCallIdByName[name] = callId
                            var argsObj = fc.optJSONObject("args")
                            if (argsObj == null && fc.opt("args") is String) {
                                argsObj = parseStrictToolArgs(fc.opt("args") as String)
                            }
                            val tc = JSONObject()
                            tc.put("id", callId)
                            tc.put("type", "function")
                            val fn = JSONObject()
                            fn.put("name", name)
                            fn.put("arguments", argsObj?.toString() ?: "{}")
                            tc.put("function", fn)
                            toolCalls.put(tc)
                        }
                    }
                    if (textBuf.isNotEmpty() || toolCalls.length() > 0 || reasoningBuf.isNotEmpty()) {
                        val asst = JSONObject()
                        asst.put("role", "assistant")
                        asst.put("content", if (textBuf.isNotEmpty()) textBuf.toString() else "")
                        if (toolCalls.length() > 0) {
                            asst.put("tool_calls", toolCalls)
                        }
                        if (reasoningBuf.isNotEmpty() && canReplayReasoning && inActiveToolLoop) {
                            asst.put("reasoning_content", reasoningBuf.toString())
                        }
                        messages.put(asst)
                    }
                    for (k in 0 until toolResponses.length()) {
                        messages.put(toolResponses.opt(k))
                    }
                } else {
                    val contentBlocks = JSONArray()
                    val toolResponses = JSONArray()
                    var hasMedia = false
                    val plainText = StringBuilder()

                    for (j in 0 until parts.length()) {
                        val p = parts.optJSONObject(j) ?: continue
                        val fr = p.optJSONObject("functionResponse") ?: p.optJSONObject("function_response")
                        if (fr != null) {
                            val name = optNonNullString(fr, "name").trim()
                            var callId = optNonNullString(fr, "id").trim()
                            if (callId.isEmpty()) {
                                val q = pendingCallIdsByName[name]
                                val pulled = if (q != null && q.isNotEmpty()) q.pollFirst() else lastSeenCallIdByName[name]
                                callId = sanitizeToolCallId(pulled, "call_$name", ++toolSeq)
                            } else {
                                callId = sanitizeToolCallId(callId, "call_$name", ++toolSeq)
                                pendingCallIdsByName[name]?.remove(callId)
                            }
                            val respObj = fr.opt("response")
                            val respText = if (respObj != null && respObj !== JSONObject.NULL) respObj.toString() else "{}"
                            val tm = JSONObject()
                            tm.put("role", "tool")
                            tm.put("tool_call_id", callId)
                            if (name.isNotEmpty()) tm.put("name", name)
                            tm.put("content", respText)
                            toolResponses.put(tm)
                            continue
                        }
                        val inline = p.optJSONObject("inlineData") ?: p.optJSONObject("inline_data")
                        if (inline != null) {
                            var mime = optNonNullString(inline, "mimeType")
                            if (mime.isEmpty()) mime = optNonNullString(inline, "mime_type")
                            if (mime.isEmpty()) mime = "image/png"
                            val data = optNonNullString(inline, "data")
                            if (data.isNotEmpty()) {
                                hasMedia = true
                                val imgPart = JSONObject()
                                imgPart.put("type", "image_url")
                                val imgUrl = JSONObject()
                                imgUrl.put("url", "data:$mime;base64,$data")
                                imgPart.put("image_url", imgUrl)
                                contentBlocks.put(imgPart)
                            }
                            continue
                        }
                        val fileData = p.optJSONObject("fileData") ?: p.optJSONObject("file_data")
                        if (fileData != null) {
                            var mime = optNonNullString(fileData, "mimeType")
                            if (mime.isEmpty()) mime = optNonNullString(fileData, "mime_type")
                            var fileUri = optNonNullString(fileData, "fileUri")
                            if (fileUri.isEmpty()) fileUri = optNonNullString(fileData, "file_uri")
                            if (mime.lowercase(Locale.US).startsWith("image/") &&
                                (fileUri.startsWith("http://") || fileUri.startsWith("https://") || fileUri.startsWith("data:"))
                            ) {
                                hasMedia = true
                                val imgPart = JSONObject()
                                imgPart.put("type", "image_url")
                                val imgUrl = JSONObject()
                                imgUrl.put("url", fileUri)
                                imgPart.put("image_url", imgUrl)
                                contentBlocks.put(imgPart)
                            } else if (fileUri.isNotEmpty() || mime.isNotEmpty()) {
                                val note = "[Attached file" +
                                    (if (mime.isNotEmpty()) " ($mime)" else "") +
                                    (if (fileUri.isNotEmpty()) ": $fileUri" else "") +
                                    "]"
                                if (plainText.isNotEmpty()) plainText.append('\n')
                                plainText.append(note)
                                val txtPart = JSONObject()
                                txtPart.put("type", "text")
                                txtPart.put("text", note)
                                contentBlocks.put(txtPart)
                            }
                            continue
                        }
                        val txt = optNonNullString(p, "text")
                        if (txt.isNotEmpty()) {
                            plainText.append(txt)
                            val txtPart = JSONObject()
                            txtPart.put("type", "text")
                            txtPart.put("text", txt)
                            contentBlocks.put(txtPart)
                        }
                    }

                    for (tr in 0 until toolResponses.length()) {
                        messages.put(toolResponses.getJSONObject(tr))
                    }
                    if (hasMedia) {
                        val um = JSONObject()
                        um.put("role", "user")
                        um.put("content", contentBlocks)
                        messages.put(um)
                    } else if (plainText.isNotEmpty()) {
                        val um = JSONObject()
                        um.put("role", "user")
                        um.put("content", plainText.toString())
                        messages.put(um)
                    }
                }
            }
        }
        if (shouldCacheOpenRouterAnthropic(providerId, actualModelId, profileJson)) {
            var markedSys = false
            for (i in 0 until messages.length()) {
                val m = messages.optJSONObject(i) ?: continue
                if (optNonNullString(m, "role") == "system") {
                    val sysStr = optNonNullString(m, "content")
                    if (sysStr.isNotEmpty() && m.opt("content") is String) {
                        m.put("content", JSONArray().put(JSONObject()
                            .put("type", "text")
                            .put("text", sysStr)
                            .put("cache_control", epochCacheControl())))
                        markedSys = true
                    }
                    break
                }
            }
            var cachedCount = 0
            for (i in messages.length() - 1 downTo 0) {
                val m = messages.optJSONObject(i) ?: continue
                if (optNonNullString(m, "role") == "system") continue
                val rawC = m.opt("content")
                if (rawC is String && rawC.isNotEmpty()) {
                    m.put("content", JSONArray().put(JSONObject()
                        .put("type", "text")
                        .put("text", rawC)
                        .put("cache_control", epochCacheControl())))
                    cachedCount++
                } else if (attachCacheControlToLastOpenRouterTextBlock(messages, i)) {
                    cachedCount++
                }
                if (cachedCount >= 2 || (markedSys && cachedCount >= 1)) break
            }
        }
        out.put("messages", messages)

        // Tools
        val gTools = geminiReq.optJSONArray("tools")
        if (gTools != null) {
            val openAiTools = JSONArray()
            for (i in 0 until gTools.length()) {
                val gt = gTools.optJSONObject(i) ?: continue
                val decls = gt.optJSONArray("functionDeclarations") ?: gt.optJSONArray("function_declarations") ?: continue
                for (j in 0 until decls.length()) {
                    val fd = decls.optJSONObject(j) ?: continue
                    val fnName = optNonNullString(fd, "name").trim()
                    if (fnName.isEmpty()) continue
                    val fnObj = JSONObject()
                    fnObj.put("name", fnName)
                    val desc = optNonNullString(fd, "description")
                    if (desc.isNotEmpty()) fnObj.put("description", desc)
                    val params = fd.optJSONObject("parameters") ?: fd.optJSONObject("parametersJsonSchema")
                    if (params != null) {
                        fnObj.put("parameters", normalizeSchemaTypes(params))
                    } else {
                        val emptyParams = JSONObject()
                        emptyParams.put("type", "object")
                        emptyParams.put("properties", JSONObject())
                        fnObj.put("parameters", emptyParams)
                    }
                    val toolWrap = JSONObject()
                    toolWrap.put("type", "function")
                    toolWrap.put("function", fnObj)
                    openAiTools.put(toolWrap)
                }
            }
            if (openAiTools.length() > 0) {
                if (shouldCacheOpenRouterAnthropic(providerId, actualModelId, profileJson)) {
                    openAiTools.optJSONObject(openAiTools.length() - 1)
                        ?.put("cache_control", epochCacheControl())
                }
                out.put("tools", openAiTools)
            }
        }

        // ToolConfig -> tool_choice
        val toolCfg = geminiReq.optJSONObject("toolConfig") ?: geminiReq.optJSONObject("tool_config")
        if (toolCfg != null) {
            val fcc = toolCfg.optJSONObject("functionCallingConfig") ?: toolCfg.optJSONObject("function_calling_config")
            if (fcc != null) {
                when (optNonNullString(fcc, "mode").trim().uppercase(Locale.US)) {
                    "NONE" -> out.put("tool_choice", "none")
                    "AUTO" -> out.put("tool_choice", "auto")
                    "ANY" -> {
                        val allowed = fcc.optJSONArray("allowedFunctionNames")
                            ?: fcc.optJSONArray("allowed_function_names")
                        if (allowed != null && allowed.length() == 1) {
                            val onlyFn = allowed.optString(0, "").trim()
                            if (onlyFn.isNotEmpty()) {
                                val fnSpec = JSONObject().put("name", onlyFn)
                                val choice = JSONObject()
                                    .put("type", "function")
                                    .put("function", fnSpec)
                                out.put("tool_choice", choice)
                            } else {
                                out.put("tool_choice", "required")
                            }
                        } else {
                            out.put("tool_choice", "required")
                        }
                    }
                }
            }
        }

        // GenerationConfig
        val genCfg = geminiReq.optJSONObject("generationConfig") ?: geminiReq.optJSONObject("generation_config")
        val isDirectOpenAIReasoning = "openai".equals(providerId, ignoreCase = true) &&
            isOpenAIReasoningModel(actualModelId)
        if (genCfg != null) {
            if (!isDirectOpenAIReasoning) {
                optFiniteDouble(genCfg, "temperature")?.let { out.put("temperature", it) }
                optFiniteDouble(genCfg, "topP", "top_p")?.let { out.put("top_p", it) }
            }
            val maxOut = optPositiveInt(genCfg, "maxOutputTokens", "max_output_tokens")
            if (maxOut > 0) {
                if (isDirectOpenAIReasoning) {
                    out.put("max_completion_tokens", maxOut)
                } else {
                    out.put("max_tokens", maxOut)
                }
            }
            val stops = genCfg.optJSONArray("stopSequences") ?: genCfg.optJSONArray("stop_sequences")
            if (stops != null && stops.length() > 0) out.put("stop", stops)

            var respMime = optNonNullString(genCfg, "responseMimeType").trim()
            if (respMime.isEmpty()) {
                respMime = optNonNullString(genCfg, "response_mime_type").trim()
            }
            if ("application/json".equals(respMime, ignoreCase = true)) {
                val respSchema = genCfg.optJSONObject("responseSchema") ?: genCfg.optJSONObject("response_schema")
                val respFmt = JSONObject()
                if (respSchema != null) {
                    respFmt.put("type", "json_schema")
                    val js = JSONObject()
                    js.put("name", "response")
                    js.put("schema", normalizeSchemaTypes(respSchema))
                    respFmt.put("json_schema", js)
                } else {
                    respFmt.put("type", "json_object")
                }
                out.put("response_format", respFmt)
            }
        }

        return out
    }

    @JvmStatic
    internal fun parseStrictToolArgs(rawArgs: String?): JSONObject? {
        if (rawArgs == null || rawArgs.trim().isEmpty()) {
            return JSONObject()
        }
        val trimmed = rawArgs.trim()
        return try {
            val tokener = JSONTokener(trimmed)
            val value = tokener.nextValue()
            if (value !is JSONObject) {
                return null
            }
            if (tokener.nextClean() != '\u0000') {
                return null
            }
            value
        } catch (_: JSONException) {
            null
        }
    }

    /**
     * Strips unsupported multimodal blocks (`image_url`, `input_audio`, binary files,
     * etc.) from an OpenAI `/v1/chat/completions` payload before sending it to a text-only
     * model (such as local `llama-server` without an mmproj). Collapses array `content`
     * back to a plain string and inserts a concise placeholder whenever stripping would otherwise
     * leave an empty message.
     */
    @JvmStatic
    fun stripUnsupportedMediaForTextOnlyModel(oaiReq: JSONObject?) {
        if (oaiReq == null) return
        val messages = oaiReq.optJSONArray("messages")
        if (messages == null || messages.length() == 0) return
        try {
            for (i in 0 until messages.length()) {
                val msg = messages.optJSONObject(i) ?: continue
                val contentObj = msg.opt("content")
                if (contentObj is JSONArray) {
                    val textOut = StringBuilder()
                    var strippedMedia = false
                    for (j in 0 until contentObj.length()) {
                        val block = contentObj.optJSONObject(j)
                        if (block == null) {
                            val raw = contentObj.opt(j)
                            if (raw is String && raw.isNotEmpty()) {
                                if (textOut.isNotEmpty()) textOut.append('\n')
                                textOut.append(raw)
                            }
                            continue
                        }
                        val type = optNonNullString(block, "type").trim().lowercase(Locale.US)
                        if ("text" == type || (type.isEmpty() && block.has("text"))) {
                            val txt = optNonNullString(block, "text")
                            if (txt.isNotEmpty()) {
                                if (textOut.isNotEmpty()) textOut.append('\n')
                                textOut.append(txt)
                            }
                        } else if ("image_url" == type ||
                            "input_image" == type ||
                            "input_audio" == type ||
                            "image" == type ||
                            "file" == type ||
                            block.has("image_url") ||
                            block.has("inlineData") ||
                            block.has("inline_data") ||
                            block.has("fileData") ||
                            block.has("file_data")
                        ) {
                            strippedMedia = true
                        }
                    }
                    if (strippedMedia) {
                        if (textOut.isNotEmpty()) {
                            textOut.append('\n').append(OMITTED_MEDIA_NOTE)
                        } else {
                            textOut.append(OMITTED_MEDIA_NOTE)
                        }
                    }
                    msg.put(
                        "content",
                        if (textOut.isNotEmpty()) textOut.toString() else if (strippedMedia) OMITTED_MEDIA_NOTE else ""
                    )
                }
            }
        } catch (_: Exception) {
        }
    }

    /**
     * Repairs OpenAI chat/completions `messages` arrays: removes orphan `role:"tool"`
     * entries, fills synthetic outputs for dangling `tool_calls`, guarantees non-empty tool
     * content, and normalizes malformed tool-call `arguments` to valid JSON objects.
     */
    @JvmStatic
    fun sanitizeOpenAiMessages(reqJson: JSONObject?) {
        if (reqJson == null) return
        try {
            val messages = reqJson.optJSONArray("messages")
            if (messages == null || messages.length() == 0) {
                return
            }
            val sanitized = JSONArray()
            val pendingCallIds = LinkedHashSet<String>()

            for (i in 0 until messages.length()) {
                val msg = messages.optJSONObject(i) ?: continue
                val role = optNonNullString(msg, "role").trim()

                if ("tool" == role) {
                    val tcId = optNonNullString(msg, "tool_call_id").trim()
                    if (tcId.isEmpty() || !pendingCallIds.contains(tcId)) {
                        continue
                    }
                    pendingCallIds.remove(tcId)
                    if (!msg.has("content") || msg.isNull("content") || optNonNullString(msg, "content").isEmpty()) {
                        msg.put("content", "(no output)")
                    }
                    sanitized.put(msg)
                    continue
                }

                if (pendingCallIds.isNotEmpty()) {
                    for (missingId in pendingCallIds) {
                        val synthetic = JSONObject()
                        synthetic.put("role", "tool")
                        synthetic.put("tool_call_id", missingId)
                        synthetic.put("content", "Tool execution did not return output (interrupted or failed).")
                        sanitized.put(synthetic)
                    }
                    pendingCallIds.clear()
                }

                if ("assistant" == role && msg.has("tool_calls")) {
                    val tcs = msg.optJSONArray("tool_calls")
                    if (tcs == null || tcs.length() == 0) {
                        msg.remove("tool_calls")
                    } else {
                        if (!msg.has("content") || msg.isNull("content")) {
                            msg.put("content", "")
                        }
                        val cleanedTcs = JSONArray()
                        for (j in 0 until tcs.length()) {
                            val tc = tcs.optJSONObject(j) ?: continue
                            var id = optNonNullString(tc, "id").trim()
                            if (id.isEmpty()) {
                                id = "call_sanitized_${i}_$j"
                                tc.put("id", id)
                            }
                            pendingCallIds.add(id)
                            val fn = tc.optJSONObject("function")
                            if (fn != null) {
                                val rawObj = fn.opt("arguments")
                                if (rawObj is JSONObject) {
                                    fn.put("arguments", rawObj.toString())
                                } else {
                                    val rawArgs = optNonNullString(fn, "arguments")
                                    if (parseStrictToolArgs(rawArgs) == null || rawArgs.trim().isEmpty()) {
                                        fn.put("arguments", "{}")
                                    }
                                }
                            }
                            cleanedTcs.put(tc)
                        }
                        if (cleanedTcs.length() == 0) {
                            msg.remove("tool_calls")
                        } else if (cleanedTcs.length() != tcs.length()) {
                            msg.put("tool_calls", cleanedTcs)
                        }
                    }
                }
                sanitized.put(msg)
            }

            if (pendingCallIds.isNotEmpty()) {
                for (missingId in pendingCallIds) {
                    val synthetic = JSONObject()
                    synthetic.put("role", "tool")
                    synthetic.put("tool_call_id", missingId)
                    synthetic.put("content", "Tool execution did not return output (interrupted or failed).")
                    sanitized.put(synthetic)
                }
                pendingCallIds.clear()
            }

            reqJson.put("messages", sanitized)
        } catch (_: Exception) {
        }
    }

    private fun isPriorityLocalTool(toolName: String?): Boolean {
        if (toolName.isNullOrEmpty()) return false
        val lower = toolName.lowercase(Locale.US)
        for (key in LOCAL_PRIORITY_TOOL_KEYS) {
            if (lower == key || lower.contains(key)) {
                return true
            }
        }
        return false
    }

    private fun truncateSchemaDescriptions(node: Any?, maxLen: Int, depth: Int = 0) {
        if (node == null || node === JSONObject.NULL || maxLen < 4 || depth > MAX_ESTIMATE_DEPTH) {
            return
        }
        if (node is JSONObject) {
            if (node.has("description") && node.opt("description") is String) {
                val d = node.optString("description", "")
                if (d.length > maxLen) {
                    try {
                        node.put("description", d.substring(0, maxLen - 3) + "...")
                    } catch (_: Exception) {
                    }
                }
            }
            val keys = node.keys()
            while (keys.hasNext()) {
                val k = keys.next()
                if ("description" != k) {
                    truncateSchemaDescriptions(node.opt(k), maxLen, depth + 1)
                }
            }
        } else if (node is JSONArray) {
            for (i in 0 until node.length()) {
                truncateSchemaDescriptions(node.opt(i), maxLen, depth + 1)
            }
        }
    }

    /**
     * Removes `<tag>...</tag>` or `<tag ...>...</tag>` blocks using plain `indexOf`
     * scans (no regex backtracking) and collapses excess blank lines.
     */
    private fun stripXmlBlock(text: String?, tag: String?): String {
        if (text.isNullOrEmpty() || tag.isNullOrEmpty()) {
            return text ?: ""
        }
        val openPrefix = "<$tag"
        val closeTag = "</$tag>"
        var sb: StringBuilder? = null
        var pos = 0
        val len = text.length
        while (pos < len) {
            val start = text.indexOf(openPrefix, pos)
            if (start < 0) break
            val afterName = start + openPrefix.length
            if (afterName >= len) break
            val next = text[afterName]
            if (next != '>' && next != ' ' && next != '\t' && next != '\n' && next != '\r') {
                if (sb == null) sb = StringBuilder(len)
                sb.append(text, pos, afterName)
                pos = afterName
                continue
            }
            val openEnd = text.indexOf('>', afterName)
            if (openEnd < 0) break
            val closeIdx = text.indexOf(closeTag, openEnd + 1)
            if (closeIdx < 0) break
            if (sb == null) sb = StringBuilder(len)
            sb.append(text, pos, start)
            pos = closeIdx + closeTag.length
        }
        if (sb == null) {
            return text
        }
        sb.append(text, pos, len)
        var out = sb.toString()
        while (out.contains("\n\n\n")) {
            out = out.replace("\n\n\n", "\n\n")
        }
        return out.trim()
    }

    private fun isSystemOrDeveloperRole(role: String): Boolean {
        return "system" == role || "developer" == role
    }

    private fun applySystemTagStrip(text: String, tags: Array<String>): String {
        var cur = text
        for (tag in tags) {
            cur = stripXmlBlock(cur, tag)
        }
        return cur
    }

    private fun stripXmlTagsFromSystemMessages(messages: JSONArray?, tags: Array<String>) {
        if (messages == null) return
        for (i in 0 until messages.length()) {
            val msg = messages.optJSONObject(i) ?: continue
            if (!isSystemOrDeveloperRole(optNonNullString(msg, "role"))) {
                continue
            }
            val content = msg.opt("content")
            try {
                if (content is String) {
                    val updated = applySystemTagStrip(content, tags)
                    if (updated != content) {
                        msg.put("content", updated)
                    }
                } else if (content is JSONArray) {
                    for (p in 0 until content.length()) {
                        val part = content.optJSONObject(p)
                        if (part != null && part.opt("text") is String) {
                            val orig = part.optString("text", "")
                            val updated = applySystemTagStrip(orig, tags)
                            if (updated != orig) {
                                part.put("text", updated)
                            }
                        }
                    }
                }
            } catch (_: Exception) {
            }
        }
    }

    /**
     * Estimates tokens for a Gemini/CloudCode `countTokens` payload targeting a compacted
     * local model: strips base64 payloads and caps system/tool schema contribution to match what
     * Stage A/B/C compaction will actually transmit to `llama-server`.
     */
    @JvmStatic
    internal fun estimateCompactedLocalGeminiTokens(reqJson: JSONObject?, localCtx: Int): Int {
        if (reqJson == null) return 1
        val inner = reqJson.optJSONObject("request") ?: reqJson
        val ctx = if (localCtx > 0) localCtx else 8192
        val sysCap = maxOf(256, ctx * 30 / 100)
        val toolsCap = maxOf(256, ctx * 35 / 100)

        var sysTokens = 0
        val sysNode = if (inner.has("systemInstruction")) {
            inner.opt("systemInstruction")
        } else {
            inner.opt("system_instruction")
        }
        if (sysNode != null) {
            val sysChars = estimateStrippedSystemChars(sysNode, 0)
            sysTokens = if (sysChars > 0L) minOf(sysCap.toLong(), maxOf(1L, (sysChars + 3L) / 4L)).toInt() else 0
        }

        var toolTokens = 0
        val toolsNode = inner.opt("tools")
        if (toolsNode != null) {
            val toolStats = LongArray(3)
            accumulatePromptEstimate(toolsNode, "tools", 0, toolStats)
            val rawToolToks = if (toolStats[0] > 0L) maxOf(1L, (toolStats[0] + 3L) / 4L) else 0L
            toolTokens = minOf(toolsCap.toLong(), rawToolToks).toInt()
        }

        val contentStats = LongArray(3)
        val contentsNode = inner.opt("contents")
        if (contentsNode != null) {
            accumulatePromptEstimate(contentsNode, "contents", 0, contentStats)
        } else if (sysNode == null && toolsNode == null) {
            accumulatePromptEstimate(inner, null, 0, contentStats)
        }
        val contentToks = (if (contentStats[0] > 0L) maxOf(1L, (contentStats[0] + 3L) / 4L) else 0L) +
            contentStats[1] * VISION_TOKENS_PER_IMAGE.toLong()

        val total = sysTokens.toLong() + toolTokens.toLong() + contentToks
        if (total <= 0L) return 1
        return minOf(Int.MAX_VALUE.toLong(), total).toInt()
    }

    private fun estimateStrippedSystemChars(node: Any?, depth: Int): Long {
        if (node == null || node === JSONObject.NULL || depth > MAX_ESTIMATE_DEPTH) return 0L
        if (node is String) {
            return applySystemTagStrip(node, LOCAL_COMPACT_STRIP_TAGS).length.toLong()
        }
        if (node is JSONObject) {
            var sum = 0L
            val keys = node.keys()
            while (keys.hasNext()) {
                sum += estimateStrippedSystemChars(node.opt(keys.next()), depth + 1)
            }
            return sum
        }
        if (node is JSONArray) {
            var sum = 0L
            for (i in 0 until node.length()) {
                sum += estimateStrippedSystemChars(node.opt(i), depth + 1)
            }
            return sum
        }
        return 0L
    }

    private fun estimateJsonSerializedChars(node: Any?, depth: Int): Int {
        if (node == null || node === JSONObject.NULL || depth > MAX_ESTIMATE_DEPTH) {
            return 4
        }
        if (node is String) {
            return node.length + 2
        }
        if (node is JSONObject) {
            var sum = 2
            val keys = node.keys()
            while (keys.hasNext()) {
                val k = keys.next()
                sum += k.length + 4 + estimateJsonSerializedChars(node.opt(k), depth + 1)
            }
            return sum
        }
        if (node is JSONArray) {
            var sum = 2
            for (i in 0 until node.length()) {
                sum += 1 + estimateJsonSerializedChars(node.opt(i), depth + 1)
            }
            return sum
        }
        return 6
    }

    private fun charsToLocalTokens(chars: Int): Int {
        if (chars <= 0) return 0
        // Conservative ~2.5 chars/token for dense code/JSON/Indonesian + --jinja chat formatting.
        return (chars * 2 + 4) / 5
    }

    private fun estimateSingleMessageTokens(msg: JSONObject?): Int {
        if (msg == null) return 0
        return LOCAL_PER_MESSAGE_OVERHEAD_TOKENS + charsToLocalTokens(estimateJsonSerializedChars(msg, 0))
    }

    private fun estimateSingleToolTokens(tool: JSONObject?): Int {
        if (tool == null) return 0
        return LOCAL_PER_TOOL_OVERHEAD_TOKENS + charsToLocalTokens(estimateJsonSerializedChars(tool, 0))
    }

    private fun estimateOpenAiPromptTokens(oaiReq: JSONObject?): Int {
        if (oaiReq == null) return 0
        var tokens = LOCAL_BASE_TEMPLATE_TOKENS
        val messages = oaiReq.optJSONArray("messages")
        if (messages != null) {
            for (i in 0 until messages.length()) {
                tokens += estimateSingleMessageTokens(messages.optJSONObject(i))
            }
        }
        val tools = oaiReq.optJSONArray("tools")
        if (tools != null) {
            for (i in 0 until tools.length()) {
                tokens += estimateSingleToolTokens(tools.optJSONObject(i))
            }
        }
        return tokens
    }

    private fun truncateWithMarker(text: String?, maxChars: Int): String {
        if (text == null || maxChars <= 0 || text.length <= maxChars) {
            return text ?: ""
        }
        if (maxChars <= LOCAL_TRUNCATION_MARKER.length) {
            return text.substring(0, maxChars)
        }
        return text.substring(0, maxChars - LOCAL_TRUNCATION_MARKER.length) + LOCAL_TRUNCATION_MARKER
    }

    /**
     * Truncates a user message while preserving the trailing `<USER_REQUEST>` block
     * (and discarding leading Paragrav metadata/context wrappers first).
     */
    @JvmStatic
    internal fun truncateUserTextPreservingRequest(text: String?, maxChars: Int): String {
        if (text == null || maxChars <= 0 || text.length <= maxChars) {
            return text ?: ""
        }
        var reqIdx = text.lastIndexOf("<USER_REQUEST>")
        if (reqIdx < 0) {
            reqIdx = text.lowercase(Locale.US).lastIndexOf("<user_request>")
        }
        if (reqIdx < 0) {
            return truncateWithMarker(text, maxChars)
        }
        val tail = text.substring(reqIdx)
        if (tail.length + LOCAL_TAIL_TRUNCATION_MARKER.length <= maxChars) {
            val headBudget = maxChars - tail.length - LOCAL_TAIL_TRUNCATION_MARKER.length
            return if (headBudget >= 48) {
                text.substring(0, headBudget) + LOCAL_TAIL_TRUNCATION_MARKER + tail
            } else {
                LOCAL_TAIL_TRUNCATION_MARKER.trim() + "\n" + tail
            }
        }
        if (tail.length <= maxChars) {
            return tail
        }
        // Even <USER_REQUEST> itself exceeds maxChars: preserve opening tag + tail end (actual question)
        val tagPrefix = "<USER_REQUEST>\n[... truncated ...]\n"
        if (maxChars <= tagPrefix.length + 16) {
            return tail.substring(tail.length - maxChars)
        }
        val keepTail = maxChars - tagPrefix.length
        return tagPrefix + tail.substring(tail.length - keepTail)
    }

    private fun countSystemMessageChars(messages: JSONArray?): Int {
        if (messages == null) return 0
        var total = 0
        for (i in 0 until messages.length()) {
            val msg = messages.optJSONObject(i) ?: continue
            if (!isSystemOrDeveloperRole(optNonNullString(msg, "role"))) continue
            val content = msg.opt("content")
            if (content is String) {
                total += content.length
            } else if (content is JSONArray) {
                for (p in 0 until content.length()) {
                    val part = content.optJSONObject(p)
                    if (part != null && part.opt("text") is String) {
                        total += part.optString("text", "").length
                    }
                }
            }
        }
        return total
    }

    private fun truncateSystemMessages(messages: JSONArray?, maxTotalChars: Int) {
        if (messages == null || maxTotalChars <= 0) return
        var remaining = maxTotalChars
        for (i in 0 until messages.length()) {
            val msg = messages.optJSONObject(i) ?: continue
            if (!isSystemOrDeveloperRole(optNonNullString(msg, "role"))) {
                continue
            }
            val content = msg.opt("content")
            try {
                if (content is String) {
                    if (content.length > remaining) {
                        msg.put("content", truncateWithMarker(content, remaining))
                        remaining = 0
                    } else {
                        remaining -= content.length
                    }
                } else if (content is JSONArray) {
                    for (p in 0 until content.length()) {
                        val part = content.optJSONObject(p)
                        if (part != null && part.opt("text") is String) {
                            val s = part.optString("text", "")
                            if (s.length > remaining) {
                                part.put("text", truncateWithMarker(s, remaining))
                                remaining = 0
                            } else {
                                remaining -= s.length
                            }
                        }
                    }
                }
            } catch (_: Exception) {
            }
        }
    }

    private fun truncateSingleMessageContent(msg: JSONObject?, maxChars: Int, preserveUserRequest: Boolean) {
        if (msg == null || maxChars <= 0) return
        val content = msg.opt("content")
        try {
            if (content is String) {
                if (content.length > maxChars) {
                    msg.put(
                        "content",
                        if (preserveUserRequest) truncateUserTextPreservingRequest(content, maxChars)
                        else truncateWithMarker(content, maxChars)
                    )
                }
            } else if (content is JSONArray) {
                var reqPartIdx = -1
                if (preserveUserRequest) {
                    for (p in content.length() - 1 downTo 0) {
                        val part = content.optJSONObject(p)
                        if (part != null && part.opt("text") is String) {
                            val s = part.optString("text", "")
                            if (s.contains("<USER_REQUEST>") || s.lowercase(Locale.US).contains("<user_request>")) {
                                reqPartIdx = p
                                break
                            }
                        }
                    }
                }
                if (reqPartIdx >= 0) {
                    for (p in 0 until content.length()) {
                        val part = content.optJSONObject(p)
                        if (part != null && part.opt("text") is String) {
                            if (p == reqPartIdx) {
                                val s = part.optString("text", "")
                                if (s.length > maxChars) {
                                    part.put("text", truncateUserTextPreservingRequest(s, maxChars))
                                }
                            } else {
                                part.put("text", "")
                            }
                        }
                    }
                    return
                }
                var remaining = maxChars
                for (p in 0 until content.length()) {
                    val part = content.optJSONObject(p)
                    if (part != null && part.opt("text") is String) {
                        val s = part.optString("text", "")
                        if (s.length > remaining) {
                            part.put("text", truncateWithMarker(s, remaining))
                            remaining = 0
                        } else {
                            remaining -= s.length
                        }
                    }
                }
            }
        } catch (_: Exception) {
        }
    }

    private fun removeLastTool(tools: JSONArray?) {
        if (tools == null || tools.length() == 0) return
        tools.remove(tools.length() - 1)
    }

    private fun cleanupToolChoiceAfterEmptyTools(oaiReq: JSONObject) {
        oaiReq.remove("tools")
        val tc = oaiReq.opt("tool_choice")
        if (tc is String) {
            if ("auto" == tc || "required" == tc) {
                oaiReq.remove("tool_choice")
            }
        } else if (tc is JSONObject) {
            oaiReq.remove("tool_choice")
        }
    }

    private fun isSingleForcedTool(tools: JSONArray?, forcedToolName: String?): Boolean {
        if (tools == null || tools.length() != 1 || forcedToolName.isNullOrEmpty()) {
            return false
        }
        val only = tools.optJSONObject(0)
        val onlyFn = only?.optJSONObject("function")
        val onlyName = if (onlyFn != null) {
            optNonNullString(onlyFn, "name").trim()
        } else if (only != null) {
            optNonNullString(only, "name").trim()
        } else {
            ""
        }
        return forcedToolName == onlyName
    }

    /**
     * Compacts an OpenAI chat request for small-context local models by truncating verbose
     * tool/parameter descriptions and capping tool definitions (keeping any forced
     * `tool_choice` function and core coding tools first).
     */
    @JvmStatic
    fun compactOpenAiRequestForLocal(oaiReq: JSONObject?, maxTools: Int) {
        compactOpenAiRequestForLocal(oaiReq, maxTools, 0)
    }

    /**
     * Compacts an OpenAI chat request for small-context local models: strips heavy non-essential
     * XML catalog blocks from system/developer messages, trims/caps tool schemas deterministically
     * for KV-cache prefix stability, trims oldest complete conversation turn groups while
     * preserving role alternation and `<USER_REQUEST>`, and clamps `max_tokens`.
     */
    @JvmStatic
    fun compactOpenAiRequestForLocal(oaiReq: JSONObject?, maxTools: Int, contextWindowTokens: Int) {
        if (oaiReq == null) return

        var messages = oaiReq.optJSONArray("messages")
        // Stage A: strip heavy XML catalog blocks while preserving identity/guidelines/rules.
        if (messages != null && messages.length() > 0) {
            stripXmlTagsFromSystemMessages(messages, LOCAL_COMPACT_STRIP_TAGS)
        }

        // Compute deterministic Stage C budgets strictly from contextWindowTokens so that
        // system prompt + tool definitions remain byte-identical across turns (KV-cache prefix reuse).
        var promptBudget = 0
        if (contextWindowTokens > 0) {
            val stableOutputReserve = minOf(2048, maxOf(512, contextWindowTokens / 4))
            val safetyMargin = maxOf(384, contextWindowTokens / 8)
            promptBudget = maxOf(512, contextWindowTokens - stableOutputReserve - safetyMargin)
        }

        // Stage A2 (deterministic system cap for KV-cache stability when contextWindowTokens > 0)
        if (contextWindowTokens > 0 && messages != null && messages.length() > 0) {
            val stableSysMaxChars = maxOf(900, ((promptBudget * 30L / 100L) * 5L / 2L).toInt())
            if (countSystemMessageChars(messages) > stableSysMaxChars) {
                stripXmlTagsFromSystemMessages(messages, arrayOf("user_rules"))
                if (countSystemMessageChars(messages) > stableSysMaxChars) {
                    truncateSystemMessages(messages, stableSysMaxChars)
                }
            }
        }

        // Stage B: compact and cap tool definitions deterministically.
        var forcedToolName = ""
        val tcObj = oaiReq.optJSONObject("tool_choice")
        if (tcObj != null) {
            val tcFn = tcObj.optJSONObject("function")
            if (tcFn != null) {
                forcedToolName = optNonNullString(tcFn, "name").trim()
            }
        }

        var tools = oaiReq.optJSONArray("tools")
        val toolTokenCache = ArrayList<Int>()
        var totalToolTokens = 0
        if (tools != null && tools.length() > 0) {
            val descLimit = if (contextWindowTokens in 1..8192) {
                64
            } else if (contextWindowTokens in 1..16384) {
                96
            } else {
                160
            }
            val limit = maxOf(8, if (maxTools <= 0) 24 else maxTools)

            val forced = ArrayList<JSONObject>()
            val prioritized = ArrayList<JSONObject>()
            val others = ArrayList<JSONObject>()
            var hadNullEntries = false

            for (i in 0 until tools.length()) {
                val t = tools.optJSONObject(i)
                if (t == null) {
                    hadNullEntries = true
                    continue
                }
                val fn = t.optJSONObject("function")
                truncateSchemaDescriptions(fn ?: t, descLimit)
                val name = if (fn != null) optNonNullString(fn, "name").trim() else optNonNullString(t, "name").trim()
                if (forcedToolName.isNotEmpty() && forcedToolName == name) {
                    forced.add(t)
                } else if (isPriorityLocalTool(name)) {
                    prioritized.add(t)
                } else {
                    others.add(t)
                }
            }

            val totalValid = forced.size + prioritized.size + others.size
            // Always place [forced, prioritized, others] in priority order so tail-trimming
            // under stableToolsBudget evicts lowest-priority tools first even when totalValid <= limit.
            if (totalValid > limit || hadNullEntries || forced.isNotEmpty() || prioritized.isNotEmpty()) {
                val trimmed = JSONArray()
                for (t in forced) {
                    if (trimmed.length() >= limit) break
                    trimmed.put(t)
                }
                for (t in prioritized) {
                    if (trimmed.length() >= limit) break
                    trimmed.put(t)
                }
                for (t in others) {
                    if (trimmed.length() >= limit) break
                    trimmed.put(t)
                }
                try {
                    oaiReq.put("tools", trimmed)
                    tools = trimmed
                } catch (_: Exception) {
                }
            }

            if (contextWindowTokens > 0) {
                val stableToolsBudget = maxOf(256, promptBudget * 35 / 100)
                for (i in 0 until tools.length()) {
                    val tok = estimateSingleToolTokens(tools.optJSONObject(i))
                    toolTokenCache.add(tok)
                    totalToolTokens += tok
                }
                if (totalToolTokens > stableToolsBudget) {
                    toolTokenCache.clear()
                    totalToolTokens = 0
                    for (i in 0 until tools.length()) {
                        val t = tools.optJSONObject(i)
                        if (t != null) {
                            val fn = t.optJSONObject("function")
                            truncateSchemaDescriptions(fn ?: t, 48)
                        }
                        val tok = estimateSingleToolTokens(t)
                        toolTokenCache.add(tok)
                        totalToolTokens += tok
                    }
                    while (totalToolTokens > stableToolsBudget && tools.length() > 0) {
                        if (isSingleForcedTool(tools, forcedToolName) &&
                            totalToolTokens <= promptBudget * 55 / 100
                        ) {
                            break
                        }
                        val lastIdx = tools.length() - 1
                        removeLastTool(tools)
                        totalToolTokens -= toolTokenCache.removeAt(lastIdx)
                    }
                    if (tools.length() == 0) {
                        cleanupToolChoiceAfterEmptyTools(oaiReq)
                        tools = null
                        totalToolTokens = 0
                    } else if (forcedToolName.isNotEmpty()) {
                        var stillHasForced = false
                        for (i in 0 until tools.length()) {
                            val t = tools.optJSONObject(i) ?: continue
                            val fn = t.optJSONObject("function")
                            val n = if (fn != null) optNonNullString(fn, "name").trim() else optNonNullString(t, "name").trim()
                            if (n == forcedToolName) {
                                stillHasForced = true
                                break
                            }
                        }
                        if (!stillHasForced) {
                            oaiReq.remove("tool_choice")
                        }
                    }
                }
            }
        }

        // Stage C: enforce context-window budget when caller supplies real n_ctx.
        if (contextWindowTokens <= 0) {
            return
        }

        // Split messages into leading system/developer prefix and conversation turns.
        messages = oaiReq.optJSONArray("messages")
        val sysMsgs = ArrayList<JSONObject>()
        val convMsgs = ArrayList<JSONObject>()
        var totalSysTokens = 0
        var totalConvTokens = 0
        var lastUserSnapshot: JSONObject? = null
        if (messages != null && messages.length() > 0) {
            var seenConv = false
            for (i in 0 until messages.length()) {
                val m = messages.optJSONObject(i) ?: continue
                val role = optNonNullString(m, "role").trim()
                if (!seenConv && isSystemOrDeveloperRole(role)) {
                    sysMsgs.add(m)
                    totalSysTokens += estimateSingleMessageTokens(m)
                } else {
                    seenConv = true
                    convMsgs.add(m)
                    totalConvTokens += estimateSingleMessageTokens(m)
                    if ("user" == role) {
                        lastUserSnapshot = m
                    }
                }
            }
        }

        val hadConvOriginally = convMsgs.isNotEmpty()
        var totalPromptTokens = LOCAL_BASE_TEMPLATE_TOKENS + totalSysTokens + totalToolTokens + totalConvTokens

        // C3: drop oldest COMPLETE turn groups (starting at each "user" message) to preserve
        // strict role alternation and valid assistant(tool_calls)->tool pairs in O(N) time.
        if (totalPromptTokens > promptBudget && convMsgs.isNotEmpty()) {
            val turnGroups = ArrayList<MutableList<JSONObject>>()
            val groupTokens = ArrayList<Int>()
            var curGroup: MutableList<JSONObject>? = null
            var curTok = 0
            for (m in convMsgs) {
                val role = optNonNullString(m, "role").trim()
                if ("user" == role || curGroup == null) {
                    if (curGroup != null && curGroup.isNotEmpty()) {
                        turnGroups.add(curGroup)
                        groupTokens.add(curTok)
                    }
                    curGroup = ArrayList()
                    curTok = 0
                }
                curGroup.add(m)
                curTok += estimateSingleMessageTokens(m)
            }
            if (curGroup != null && curGroup.isNotEmpty()) {
                turnGroups.add(curGroup)
                groupTokens.add(curTok)
            }

            while (totalPromptTokens > promptBudget && turnGroups.size > 1) {
                turnGroups.removeAt(0)
                val dropped = groupTokens.removeAt(0)
                totalConvTokens -= dropped
                totalPromptTokens -= dropped
            }

            // If still over budget within the final turn group, trim oldest internal
            // assistant(+tool) rounds after the group's user message, then truncate bulky
            // tool outputs, then truncate the user message while preserving <USER_REQUEST>.
            if (totalPromptTokens > promptBudget && turnGroups.size == 1) {
                val lastGroup = turnGroups[0]
                while (totalPromptTokens > promptBudget && lastGroup.size > 3) {
                    val dropStart = if ("user" == optNonNullString(lastGroup[0], "role").trim()) 1 else 0
                    if (dropStart >= lastGroup.size - 1) break
                    var dropEnd = dropStart + 1
                    while (dropEnd < lastGroup.size &&
                        "tool" == optNonNullString(lastGroup[dropEnd], "role").trim()
                    ) {
                        dropEnd++
                    }
                    if (dropEnd >= lastGroup.size) break
                    var droppedToks = 0
                    for (k in dropEnd - 1 downTo dropStart) {
                        droppedToks += estimateSingleMessageTokens(lastGroup.removeAt(k))
                    }
                    totalConvTokens -= droppedToks
                    totalPromptTokens -= droppedToks
                }

                // 2) Truncate large tool outputs inside the remaining turn group.
                if (totalPromptTokens > promptBudget) {
                    for (m in lastGroup) {
                        if (totalPromptTokens <= promptBudget) break
                        if ("tool" == optNonNullString(m, "role").trim()) {
                            val before = estimateSingleMessageTokens(m)
                            val excessToks = totalPromptTokens - promptBudget
                            val targetToks = maxOf(96, before - excessToks)
                            val maxChars = maxOf(200, (targetToks - LOCAL_PER_MESSAGE_OVERHEAD_TOKENS) * 5 / 2)
                            truncateSingleMessageContent(m, maxChars, false)
                            val after = estimateSingleMessageTokens(m)
                            totalConvTokens -= (before - after)
                            totalPromptTokens -= (before - after)
                        }
                    }
                }

                // 3) Truncate the remaining user message preserving <USER_REQUEST> tail.
                if (totalPromptTokens > promptBudget) {
                    for (k in lastGroup.size - 1 downTo 0) {
                        if (totalPromptTokens <= promptBudget) break
                        val m = lastGroup[k]
                        if ("user" == optNonNullString(m, "role").trim()) {
                            val before = estimateSingleMessageTokens(m)
                            val otherToks = maxOf(0, totalPromptTokens - before)
                            val availToks = maxOf(128, promptBudget - otherToks)
                            val maxChars = maxOf(128, (availToks - LOCAL_PER_MESSAGE_OVERHEAD_TOKENS - 24) * 5 / 2)
                            truncateSingleMessageContent(m, maxChars, true)
                            val after = estimateSingleMessageTokens(m)
                            totalConvTokens -= (before - after)
                            totalPromptTokens -= (before - after)
                        }
                    }
                }
            }

            // Rebuild convMsgs from surviving turnGroups
            convMsgs.clear()
            for (g in turnGroups) {
                convMsgs.addAll(g)
            }

            // Emergency fallback: ONLY drop tools if system + tools alone leave < 256 tokens
            // of conversation room (never mutate stable KV-cache tool prefix on normal long turns).
            if (totalPromptTokens > promptBudget &&
                (LOCAL_BASE_TEMPLATE_TOKENS + totalSysTokens + totalToolTokens + 256 > promptBudget) &&
                tools != null && tools.length() > 0
            ) {
                while (totalPromptTokens > promptBudget && tools.length() > 0) {
                    val lastIdx = tools.length() - 1
                    removeLastTool(tools)
                    val popped = if (lastIdx < toolTokenCache.size) toolTokenCache.removeAt(lastIdx) else 0
                    totalToolTokens -= popped
                    totalPromptTokens -= popped
                }
                if (tools.length() == 0) {
                    cleanupToolChoiceAfterEmptyTools(oaiReq)
                    tools = null
                }
            }
        }

        // Ensure valid role alternation (never system -> assistant) and >= 1 non-system message.
        if (hadConvOriginally) {
            while (convMsgs.size > 1 && "user" != optNonNullString(convMsgs[0], "role").trim()) {
                convMsgs.removeAt(0)
            }
            if (convMsgs.isEmpty()) {
                if (lastUserSnapshot != null) {
                    convMsgs.add(lastUserSnapshot)
                } else {
                    try {
                        convMsgs.add(JSONObject().put("role", "user").put("content", "Continue."))
                    } catch (_: Exception) {
                    }
                }
            } else if ("user" != optNonNullString(convMsgs[0], "role").trim()) {
                try {
                    convMsgs.add(0, JSONObject().put("role", "user").put("content", "Continue."))
                } catch (_: Exception) {
                }
            }
        }

        if (messages != null) {
            val rebuilt = JSONArray()
            for (m in sysMsgs) rebuilt.put(m)
            for (m in convMsgs) rebuilt.put(m)
            try {
                oaiReq.put("messages", rebuilt)
            } catch (_: Exception) {
            }
            sanitizeOpenAiMessages(oaiReq)
            // Post-sanitize guard: guarantee >= 1 non-system message starting with user
            if (hadConvOriginally) {
                val afterSan = oaiReq.optJSONArray("messages")
                var nonSysCount = 0
                var firstNonSysIdx = -1
                if (afterSan != null) {
                    for (i in 0 until afterSan.length()) {
                        val m = afterSan.optJSONObject(i)
                        if (m != null && !isSystemOrDeveloperRole(optNonNullString(m, "role").trim())) {
                            if (firstNonSysIdx < 0) firstNonSysIdx = i
                            nonSysCount++
                        }
                    }
                }
                if (nonSysCount == 0 && afterSan != null) {
                    try {
                        afterSan.put(
                            lastUserSnapshot ?: JSONObject().put("role", "user").put("content", "Continue.")
                        )
                    } catch (_: Exception) {
                    }
                } else if (firstNonSysIdx >= 0 && afterSan != null) {
                    val firstNonSys = afterSan.optJSONObject(firstNonSysIdx)
                    if (firstNonSys != null && "user" != optNonNullString(firstNonSys, "role").trim()) {
                        val fixed = JSONArray()
                        for (i in 0 until firstNonSysIdx) fixed.put(afterSan.opt(i))
                        try {
                            fixed.put(JSONObject().put("role", "user").put("content", "Continue."))
                        } catch (_: Exception) {
                        }
                        for (i in firstNonSysIdx until afterSan.length()) fixed.put(afterSan.opt(i))
                        try {
                            oaiReq.put("messages", fixed)
                        } catch (_: Exception) {
                        }
                    }
                }
            }
        }

        // C4: ALWAYS clamp max_tokens (even when requestedOut == 0 / omitted) so llama-server
        // reserves output budget cleanly without overflowing n_ctx or OOMing.
        val requestedOut = oaiReq.optInt("max_tokens", 0)
        val finalEst = estimateOpenAiPromptTokens(oaiReq)
        val remainingCtx = maxOf(128, contextWindowTokens - finalEst - 128)
        val defaultOutCap = minOf(4096, maxOf(256, contextWindowTokens / 4))
        try {
            if (requestedOut > 0) {
                val maxSafeOut = minOf(requestedOut, remainingCtx)
                if (maxSafeOut < requestedOut) {
                    oaiReq.put("max_tokens", maxSafeOut)
                }
            } else {
                oaiReq.put("max_tokens", minOf(defaultOutCap, remainingCtx))
            }
        } catch (_: Exception) {
        }
    }

    @JvmStatic
    @Throws(Exception::class)
    fun streamOpenAiSseToCloudCode(upstream: InputStream, clientOut: OutputStream) {
        streamOpenAiSseToCloudCode(upstream, clientOut, null, 0, true, false)
    }

    @JvmStatic
    @Throws(Exception::class)
    internal fun streamOpenAiSseToCloudCode(
        upstream: InputStream,
        clientOut: OutputStream,
        metrics: CloudCodeHybridProxy.StreamMetrics?
    ) {
        streamOpenAiSseToCloudCode(upstream, clientOut, metrics, 0, true, false)
    }

    @JvmStatic
    @Throws(Exception::class)
    internal fun streamOpenAiSseToCloudCode(
        upstream: InputStream,
        clientOut: OutputStream,
        metrics: CloudCodeHybridProxy.StreamMetrics?,
        approxPromptTokens: Int
    ) {
        streamOpenAiSseToCloudCode(upstream, clientOut, metrics, approxPromptTokens, true, false)
    }

    @JvmStatic
    @Throws(Exception::class)
    internal fun streamOpenAiSseToCloudCode(
        upstream: InputStream,
        clientOut: OutputStream,
        metrics: CloudCodeHybridProxy.StreamMetrics?,
        approxPromptTokens: Int,
        supportsThinking: Boolean,
        nativeGenAi: Boolean = false
    ) {
        val writeLock = Any()
        val lastWireWriteMs = AtomicLong(System.currentTimeMillis())
        val streamFinished = AtomicBoolean(false)
        synchronized(writeLock) {
            writeSseHeaders(clientOut, metrics)
            lastWireWriteMs.set(System.currentTimeMillis())
        }

        val keepaliveMs = sseKeepaliveIntervalMs
        val keepaliveFutureRef = AtomicReference<ScheduledFuture<*>?>(null)
        var keepaliveFuture: ScheduledFuture<*>? = null
        if (keepaliveMs > 0L) {
            val pollDelay = maxOf(50L, minOf(keepaliveMs, 2000L))
            keepaliveFuture = SSE_KEEPALIVE_SCHEDULER.scheduleWithFixedDelay({
                if (streamFinished.get()) return@scheduleWithFixedDelay
                val now = System.currentTimeMillis()
                if (now - lastWireWriteMs.get() < keepaliveMs) return@scheduleWithFixedDelay
                synchronized(writeLock) {
                    if (streamFinished.get()) return@scheduleWithFixedDelay
                    if (System.currentTimeMillis() - lastWireWriteMs.get() < keepaliveMs) return@scheduleWithFixedDelay
                    try {
                        CloudCodeHybridProxy.writeHttpChunk(clientOut, SSE_KEEPALIVE_BYTES)
                        lastWireWriteMs.set(System.currentTimeMillis())
                        metrics?.markActivity()
                    } catch (_: IOException) {
                        // Stop firing keepalives on broken/stalled socket; main loop handles teardown.
                        streamFinished.set(true)
                        keepaliveFutureRef.get()?.cancel(false)
                    }
                }
            }, pollDelay, pollDelay, TimeUnit.MILLISECONDS)
            keepaliveFutureRef.set(keepaliveFuture)
        }

        val tcIds = HashMap<Int, String>()
        val tcNames = TreeMap<Int, String>()
        val tcArgs = HashMap<Int, StringBuilder>()
        val tcOverflowed = HashSet<Int>()
        var toolCallsFlushed = false
        var emittedUsage = false
        var emittedVisibleContent = false
        val fallbackReasoning = if (supportsThinking) null else StringBuilder()
        var approxOutputChars = 0

        try {
            BufferedReader(InputStreamReader(upstream, StandardCharsets.UTF_8), SSE_READER_BUFFER_CHARS).use { reader ->
                var firstLine = true
                while (true) {
                    var line = reader.readLine() ?: break
                    if (firstLine) {
                        firstLine = false
                        if (line.isNotEmpty() && line[0] == '\uFEFF') {
                            line = line.substring(1)
                        }
                    }
                    if (!line.startsWith("data:")) continue
                    val data = line.substring(5).trim()
                    if (data.isEmpty()) continue
                    if ("[DONE]" == data) {
                        if (!toolCallsFlushed && tcNames.isNotEmpty()) {
                            synchronized(writeLock) {
                                flushPendingOpenAiToolCalls(tcIds, tcNames, tcArgs, tcOverflowed, "STOP", null, clientOut, metrics, nativeGenAi)
                                lastWireWriteMs.set(System.currentTimeMillis())
                            }
                            toolCallsFlushed = true
                            emittedVisibleContent = true
                        }
                        break
                    }
                    val chunk: JSONObject = try {
                        JSONObject(data)
                    } catch (_: Exception) {
                        continue
                    }

                    var usage = chunk.optJSONObject("usage")
                    if (!hasPositiveUsage(usage)) {
                        usage = null
                    }
                    val choices = chunk.optJSONArray("choices")
                    if (choices == null || choices.length() == 0) {
                        if (chunk.has("error") && !chunk.isNull("error")) {
                            val errVal = chunk.opt("error")
                            val detail = if (errVal is JSONObject) {
                                val errType = optNonNullString(errVal, "type")
                                val errMsg = optNonNullString(errVal, "message")
                                when {
                                    errMsg.isNotEmpty() -> if (errType.isEmpty()) errMsg else "$errType: $errMsg"
                                    errType.isNotEmpty() -> errType
                                    else -> errVal.toString()
                                }
                            } else {
                                errVal?.toString().orEmpty()
                            }
                            throw IOException("OpenAI SSE error: $detail")
                        }
                        if (usage != null) {
                            val resp = JSONObject()
                            resp.put("usageMetadata", openAiUsageToGemini(usage))
                            synchronized(writeLock) {
                                writeCloudCodeSseEvent(clientOut, resp, metrics, nativeGenAi)
                                lastWireWriteMs.set(System.currentTimeMillis())
                            }
                            emittedUsage = true
                        }
                        continue
                    }
                    val ch = choices.optJSONObject(0) ?: continue
                    val delta = ch.optJSONObject("delta")
                    val finishReason = optNonNullString(ch, "finish_reason")

                    if (delta != null) {
                        var reasoning = optNonNullString(delta, "reasoning_content")
                        if (reasoning.isEmpty()) {
                            reasoning = optNonNullString(delta, "reasoning")
                        }
                        if (reasoning.isNotEmpty()) {
                            approxOutputChars += reasoning.length
                            if (supportsThinking) {
                                val p = JSONObject()
                                p.put("text", reasoning)
                                p.put("thought", true)
                                synchronized(writeLock) {
                                    writeCloudCodePartsEvent(clientOut, JSONArray().put(p), null, usage, metrics, nativeGenAi)
                                    lastWireWriteMs.set(System.currentTimeMillis())
                                }
                                if (usage != null) {
                                    emittedUsage = true
                                    usage = null
                                }
                            } else if (fallbackReasoning != null && fallbackReasoning.length < MAX_FALLBACK_REASONING_CHARS) {
                                val room = MAX_FALLBACK_REASONING_CHARS - fallbackReasoning.length
                                fallbackReasoning.append(if (reasoning.length <= room) reasoning else reasoning.substring(0, room))
                            }
                        }
                        val text = optNonNullString(delta, "content")
                        if (text.isNotEmpty()) {
                            approxOutputChars += text.length
                            emittedVisibleContent = true
                            val p = JSONObject()
                            p.put("text", text)
                            synchronized(writeLock) {
                                writeCloudCodePartsEvent(clientOut, JSONArray().put(p), null, usage, metrics, nativeGenAi)
                                lastWireWriteMs.set(System.currentTimeMillis())
                            }
                            if (usage != null) {
                                emittedUsage = true
                                usage = null
                            }
                        }
                        val tcs = delta.optJSONArray("tool_calls")
                        if (tcs != null) {
                            for (i in 0 until tcs.length()) {
                                val tc = tcs.optJSONObject(i) ?: continue
                                var idx = tc.optInt("index", i)
                                if (idx < 0) idx = i
                                if (!tcNames.containsKey(idx) && !tcIds.containsKey(idx) &&
                                    tcNames.size >= MAX_STREAM_TOOL_CALLS
                                ) {
                                    continue
                                }
                                val id = optNonNullString(tc, "id").trim()
                                if (id.isNotEmpty()) tcIds[idx] = id
                                val fn = tc.optJSONObject("function")
                                if (fn != null) {
                                    val name = optNonNullString(fn, "name")
                                    if (name.isNotEmpty()) {
                                        val existingName = tcNames[idx]
                                        if (existingName.isNullOrEmpty()) {
                                            tcNames[idx] = name
                                        } else if (existingName != name && existingName.length + name.length <= 256) {
                                            tcNames[idx] = existingName + name
                                        }
                                    }
                                    val argFrag = optNonNullString(fn, "arguments")
                                    if (argFrag.isNotEmpty() && !tcOverflowed.contains(idx)) {
                                        approxOutputChars += argFrag.length
                                        val sb = tcArgs.getOrPut(idx) { StringBuilder() }
                                        if (sb.length + argFrag.length > MAX_TOOL_ARGS_CHARS) {
                                            tcOverflowed.add(idx)
                                            sb.setLength(0)
                                        } else {
                                            sb.append(argFrag)
                                        }
                                    }
                                }
                            }
                        }
                    }

                    if (finishReason.isNotEmpty() && "null" != finishReason) {
                        val gFinish = mapOpenAiFinishReason(finishReason)
                        if (tcNames.isNotEmpty() && !toolCallsFlushed) {
                            synchronized(writeLock) {
                                flushPendingOpenAiToolCalls(tcIds, tcNames, tcArgs, tcOverflowed, gFinish, usage, clientOut, metrics, nativeGenAi)
                                lastWireWriteMs.set(System.currentTimeMillis())
                            }
                            toolCallsFlushed = true
                            emittedVisibleContent = true
                            if (usage != null) {
                                emittedUsage = true
                            }
                        } else {
                            val finalParts = JSONArray()
                            if (!emittedVisibleContent && fallbackReasoning != null && fallbackReasoning.isNotEmpty()) {
                                finalParts.put(JSONObject().put("text", fallbackReasoning.toString()))
                                fallbackReasoning.setLength(0)
                                emittedVisibleContent = true
                            }
                            synchronized(writeLock) {
                                writeCloudCodePartsEvent(clientOut, finalParts, gFinish, usage, metrics, nativeGenAi)
                                lastWireWriteMs.set(System.currentTimeMillis())
                            }
                            if (usage != null) {
                                emittedUsage = true
                            }
                        }
                    } else if (usage != null) {
                        val resp = JSONObject()
                        resp.put("usageMetadata", openAiUsageToGemini(usage))
                        synchronized(writeLock) {
                            writeCloudCodeSseEvent(clientOut, resp, metrics, nativeGenAi)
                            lastWireWriteMs.set(System.currentTimeMillis())
                        }
                        emittedUsage = true
                    }
                }
            }
            if (!toolCallsFlushed && tcNames.isNotEmpty()) {
                synchronized(writeLock) {
                    flushPendingOpenAiToolCalls(tcIds, tcNames, tcArgs, tcOverflowed, "STOP", null, clientOut, metrics, nativeGenAi)
                    lastWireWriteMs.set(System.currentTimeMillis())
                }
                toolCallsFlushed = true
                emittedVisibleContent = true
            }
            if (!emittedVisibleContent && fallbackReasoning != null && fallbackReasoning.isNotEmpty()) {
                val fallbackParts = JSONArray().put(JSONObject().put("text", fallbackReasoning.toString()))
                fallbackReasoning.setLength(0)
                emittedVisibleContent = true
                synchronized(writeLock) {
                    writeCloudCodePartsEvent(clientOut, fallbackParts, "STOP", null, metrics, nativeGenAi)
                    lastWireWriteMs.set(System.currentTimeMillis())
                }
            }
            if (!emittedUsage && approxPromptTokens > 0) {
                val estComp = if (approxOutputChars > 0) maxOf(1, (approxOutputChars + 3) / 4) else 0
                val fallbackUsage = JSONObject()
                fallbackUsage.put("prompt_tokens", approxPromptTokens)
                fallbackUsage.put("completion_tokens", estComp)
                fallbackUsage.put("total_tokens", approxPromptTokens + estComp)
                val resp = JSONObject()
                resp.put("usageMetadata", openAiUsageToGemini(fallbackUsage))
                synchronized(writeLock) {
                    writeCloudCodeSseEvent(clientOut, resp, metrics, nativeGenAi)
                    lastWireWriteMs.set(System.currentTimeMillis())
                }
            }
            // Emit terminating chunk strictly on clean EOF under writeLock after disabling keepalive
            // so a keepalive comment can never race after 0\r\n\r\n.
            synchronized(writeLock) {
                streamFinished.set(true)
                CloudCodeHybridProxy.writeHttpChunkTerminator(clientOut)
            }
        } finally {
            streamFinished.set(true)
            keepaliveFuture?.cancel(false)
        }
    }

    @Throws(Exception::class)
    private fun flushPendingOpenAiToolCalls(
        tcIds: Map<Int, String>,
        tcNames: Map<Int, String>,
        tcArgs: Map<Int, StringBuilder>,
        tcOverflowed: Set<Int>?,
        finishReason: String,
        openAiUsage: JSONObject?,
        clientOut: OutputStream,
        metrics: CloudCodeHybridProxy.StreamMetrics?,
        nativeGenAi: Boolean = false
    ) {
        val parts = JSONArray()
        for ((idx, rawName) in tcNames) {
            val name = rawName.trim()
            if (name.isEmpty()) continue
            var id = tcIds[idx] ?: "call_$idx"
            if (id.trim().isEmpty()) {
                id = "call_$idx"
            }
            val part = JSONObject()
            if (tcOverflowed != null && tcOverflowed.contains(idx)) {
                part.put("text", "[Tool call '$name' skipped: arguments exceeded size limit]")
            } else {
                val rawArgs = tcArgs[idx]?.toString() ?: "{}"
                val argsObj = parseStrictToolArgs(rawArgs)
                if (argsObj == null) {
                    part.put("text", "[Tool call '$name' skipped: malformed JSON arguments from model]")
                } else {
                    val fc = JSONObject()
                    fc.put("id", id)
                    fc.put("name", name)
                    fc.put("args", argsObj)
                    part.put("functionCall", fc)
                }
            }
            parts.put(part)
        }
        writeCloudCodePartsEvent(clientOut, parts, finishReason, openAiUsage, metrics, nativeGenAi)
    }

    @JvmStatic
    @Throws(Exception::class)
    fun convertOpenAiJsonToCloudCode(openAiResp: JSONObject): JSONObject {
        return convertOpenAiJsonToCloudCode(openAiResp, 0)
    }

    @JvmStatic
    @Throws(Exception::class)
    internal fun convertOpenAiJsonToCloudCode(openAiResp: JSONObject, approxPromptTokens: Int): JSONObject {
        return convertOpenAiJsonToCloudCode(openAiResp, approxPromptTokens, true)
    }

    @JvmStatic
    @Throws(Exception::class)
    internal fun convertOpenAiJsonToCloudCode(
        openAiResp: JSONObject,
        approxPromptTokens: Int,
        supportsThinking: Boolean
    ): JSONObject {
        val parts = JSONArray()
        var finishReason = "STOP"
        var approxOutputChars = 0
        val choices = openAiResp.optJSONArray("choices")
        if (choices != null && choices.length() > 0) {
            val ch = choices.optJSONObject(0)
            if (ch != null) {
                val rawFinish = optNonNullString(ch, "finish_reason")
                finishReason = mapOpenAiFinishReason(if (rawFinish.isEmpty()) "stop" else rawFinish)
                val msg = ch.optJSONObject("message")
                if (msg != null) {
                    var reasoning = optNonNullString(msg, "reasoning_content")
                    if (reasoning.isEmpty()) {
                        reasoning = optNonNullString(msg, "reasoning")
                    }
                    val content = optNonNullString(msg, "content")
                    val tcs = msg.optJSONArray("tool_calls")
                    val hasToolCalls = tcs != null && tcs.length() > 0
                    if (reasoning.isNotEmpty()) {
                        approxOutputChars += reasoning.length
                        if (supportsThinking) {
                            val tp = JSONObject()
                            tp.put("text", reasoning)
                            tp.put("thought", true)
                            parts.put(tp)
                        } else if (content.isEmpty() && !hasToolCalls) {
                            val tp = JSONObject()
                            tp.put("text", reasoning)
                            parts.put(tp)
                        }
                    }
                    if (content.isNotEmpty()) {
                        approxOutputChars += content.length
                        val p = JSONObject()
                        p.put("text", content)
                        parts.put(p)
                    }
                    if (tcs != null) {
                        for (i in 0 until tcs.length()) {
                            val tc = tcs.optJSONObject(i) ?: continue
                            val fn = tc.optJSONObject("function") ?: continue
                            val name = optNonNullString(fn, "name").trim()
                            if (name.isEmpty()) continue
                            val rawArgs = optNonNullString(fn, "arguments")
                            approxOutputChars += rawArgs.length
                            val argsObj = parseStrictToolArgs(rawArgs)
                            val p = JSONObject()
                            if (argsObj == null) {
                                p.put("text", "[Tool call '$name' skipped: malformed JSON arguments from model]")
                            } else {
                                val fc = JSONObject()
                                val tcId = optNonNullString(tc, "id").trim()
                                fc.put("id", if (tcId.isEmpty()) "call_$i" else tcId)
                                fc.put("name", name)
                                fc.put("args", argsObj)
                                p.put("functionCall", fc)
                            }
                            parts.put(p)
                        }
                    }
                }
            }
        }
        var usage = openAiResp.optJSONObject("usage")
        if (!hasPositiveUsage(usage)) {
            usage = null
        }
        if (usage == null && approxPromptTokens > 0) {
            val estComp = if (approxOutputChars > 0) maxOf(1, (approxOutputChars + 3) / 4) else 0
            usage = JSONObject()
            usage.put("prompt_tokens", approxPromptTokens)
            usage.put("completion_tokens", estComp)
            usage.put("total_tokens", approxPromptTokens + estComp)
        }
        val inner = buildCloudCodeResponseObject(parts, finishReason, usage)
        val wrapper = JSONObject()
        wrapper.put("response", inner)
        return wrapper
    }

    // -------------------------------------------------------------------------
    // Gemini -> Anthropic
    // -------------------------------------------------------------------------

    @JvmStatic
    @Throws(Exception::class)
    fun geminiToAnthropicRequest(
        geminiReq: JSONObject,
        actualModelId: String,
        profileJson: JSONObject?,
        stream: Boolean
    ): JSONObject {
        return geminiToAnthropicRequest(geminiReq, actualModelId, profileJson, stream, "")
    }

    @JvmStatic
    @Throws(Exception::class)
    fun geminiToAnthropicRequest(
        geminiReq: JSONObject,
        actualModelId: String,
        profileJson: JSONObject?,
        stream: Boolean,
        reasoningEffort: String?
    ): JSONObject {
        val out = JSONObject()
        out.put("model", actualModelId)
        out.put("stream", stream)

        var maxTokens = 0
        var reqMaxTokens = 0
        val genCfg = geminiReq.optJSONObject("generationConfig") ?: geminiReq.optJSONObject("generation_config")
        if (genCfg != null) {
            maxTokens = optPositiveInt(genCfg, "maxOutputTokens", "max_output_tokens")
            reqMaxTokens = maxTokens
            // Anthropic rejects specifying both temperature and top_p; prefer temperature.
            val temp = optFiniteDouble(genCfg, "temperature")
            val topP = optFiniteDouble(genCfg, "topP", "top_p")
            if (temp != null) {
                out.put("temperature", temp)
            } else if (topP != null) {
                out.put("top_p", topP)
            }
            val stops = genCfg.optJSONArray("stopSequences") ?: genCfg.optJSONArray("stop_sequences")
            if (stops != null && stops.length() > 0) out.put("stop_sequences", stops)
        }
        var modelMaxOutput = 0
        if (profileJson != null) {
            val mArr = profileJson.optJSONArray("models")
            if (mArr != null) {
                for (i in 0 until mArr.length()) {
                    val m = mArr.optJSONObject(i)
                    if (m != null && actualModelId == m.optString("modelId")) {
                        modelMaxOutput = m.optLong("maxOutputTokens", 16384L).toInt()
                        break
                    }
                }
            }
        }
        if (maxTokens <= 0 && modelMaxOutput > 0) maxTokens = modelMaxOutput
        if (maxTokens <= 0) maxTokens = 16384
        val normEffort = AiProfileStore.normalizeEffortValue(reasoningEffort)
        if (normEffort.isNotEmpty() && "none" != normEffort) {
            if (isAnthropicAdaptiveThinkingModel(actualModelId)) {
                val mapped = mapEffortToAnthropicOutputEffort(normEffort, actualModelId)
                if (mapped.isNotEmpty()) {
                    out.put("thinking", JSONObject().put("type", "adaptive"))
                    out.put("output_config", JSONObject().put("effort", mapped))
                    out.remove("temperature")
                    out.remove("top_p")
                }
            } else {
                var budget = 0
                if (reqMaxTokens > 0 && reqMaxTokens <= 4096 && profileJson == null) {
                    budget = mapEffortToAnthropicBudget(normEffort, maxTokens)
                } else {
                    val desiredBudget = mapEffortToAnthropicBudget(normEffort, 0)
                    val ceiling = if (modelMaxOutput > 0) modelMaxOutput else 64000
                    val headroom = if (desiredBudget >= 16384 && ceiling >= desiredBudget + 8192) 8192 else 4096
                    if (maxTokens < desiredBudget + headroom) {
                        maxTokens = minOf(ceiling, desiredBudget + headroom)
                    }
                    budget = desiredBudget
                    if (maxTokens - budget < 4096) {
                        val maxHeadroom = if (maxTokens / 2 in 1..4096) maxTokens / 2 else 4096
                        budget = maxOf(1024, maxTokens - maxHeadroom)
                    }
                }
                if (budget > 0) {
                    if (maxTokens <= budget) {
                        maxTokens = budget + 4096
                    }
                    val thinking = JSONObject()
                    thinking.put("type", "enabled")
                    thinking.put("budget_tokens", budget)
                    out.put("thinking", thinking)
                    out.remove("temperature")
                    out.remove("top_p")
                }
            }
        }
        out.put("max_tokens", maxTokens)

        val cacheEnabled = shouldCacheAnthropicRequest(profileJson, actualModelId)
        val sysInst = geminiReq.optJSONObject("systemInstruction") ?: geminiReq.optJSONObject("system_instruction")
        if (sysInst != null) {
            val sysText = extractPartsText(sysInst.optJSONArray("parts"))
            if (sysText.isNotEmpty()) {
                if (cacheEnabled) {
                    out.put("system", JSONArray().put(JSONObject()
                        .put("type", "text")
                        .put("text", sysText)
                        .put("cache_control", epochCacheControl())))
                } else {
                    out.put("system", sysText)
                }
            }
        }

        val contents = geminiReq.optJSONArray("contents")
        val anthMessages = JSONArray()
        val pendingCallIdsByName = HashMap<String, ArrayDeque<String>>()
        val lastSeenCallIdByName = HashMap<String, String>()
        var toolSeq = 0

        if (contents != null) {
            for (i in 0 until contents.length()) {
                val turn = contents.optJSONObject(i) ?: continue
                val rawRole = turn.optString("role", "user").trim().lowercase(Locale.US)
                val isAssistantTurn = "model" == rawRole || "assistant" == rawRole
                val parts = turn.optJSONArray("parts") ?: continue

                val assistantBlocks = JSONArray()
                val userBlocks = JSONArray()
                val toolResultBlocks = JSONArray()
                for (j in 0 until parts.length()) {
                    val p = parts.optJSONObject(j) ?: continue
                    if (p.optBoolean("thought", false)) {
                        val sig = optNonNullString(p, "thoughtSignature").trim()
                        if (sig.isNotEmpty()) {
                            if (p.optBoolean("redactedThinking", false)) {
                                assistantBlocks.put(JSONObject()
                                    .put("type", "redacted_thinking")
                                    .put("data", sig))
                            } else {
                                assistantBlocks.put(JSONObject()
                                    .put("type", "thinking")
                                    .put("thinking", optNonNullString(p, "text"))
                                    .put("signature", sig))
                            }
                        }
                        continue
                    }
                    val fc = p.optJSONObject("functionCall") ?: p.optJSONObject("function_call")
                    if (fc != null) {
                        val name = optNonNullString(fc, "name").trim()
                        if (name.isEmpty()) continue
                        val callId = sanitizeToolCallId(optNonNullString(fc, "id"), "toolu_$name", ++toolSeq)
                        pendingCallIdsByName.getOrPut(name) { ArrayDeque() }.addLast(callId)
                        lastSeenCallIdByName[name] = callId
                        var argsObj = fc.optJSONObject("args")
                        if (argsObj == null && fc.opt("args") is String) {
                            argsObj = parseStrictToolArgs(fc.opt("args") as String)
                        }
                        val tu = JSONObject()
                        tu.put("type", "tool_use")
                        tu.put("id", callId)
                        tu.put("name", name)
                        tu.put("input", argsObj ?: JSONObject())
                        assistantBlocks.put(tu)
                        continue
                    }
                    val fr = p.optJSONObject("functionResponse") ?: p.optJSONObject("function_response")
                    if (fr != null) {
                        val name = optNonNullString(fr, "name").trim()
                        var callId = optNonNullString(fr, "id").trim()
                        if (callId.isEmpty()) {
                            val q = pendingCallIdsByName[name]
                            val pulled = if (q != null && q.isNotEmpty()) q.pollFirst() else lastSeenCallIdByName[name]
                            callId = sanitizeToolCallId(pulled, "toolu_$name", ++toolSeq)
                        } else {
                            callId = sanitizeToolCallId(callId, "toolu_$name", ++toolSeq)
                            pendingCallIdsByName[name]?.remove(callId)
                        }
                        val respObj = fr.opt("response")
                        val tr = JSONObject()
                        tr.put("type", "tool_result")
                        tr.put("tool_use_id", callId)
                        tr.put("content", if (respObj != null && respObj !== JSONObject.NULL) respObj.toString() else "{}")
                        toolResultBlocks.put(tr)
                        continue
                    }
                    val inline = p.optJSONObject("inlineData") ?: p.optJSONObject("inline_data")
                    if (inline != null) {
                        var mime = optNonNullString(inline, "mimeType")
                        if (mime.isEmpty()) mime = optNonNullString(inline, "mime_type")
                        if (mime.isEmpty()) mime = "image/png"
                        val data = optNonNullString(inline, "data")
                        if (data.isNotEmpty()) {
                            val img = JSONObject()
                            img.put("type", if (mime.lowercase(Locale.US).contains("pdf")) "document" else "image")
                            val src = JSONObject()
                            src.put("type", "base64")
                            src.put("media_type", mime)
                            src.put("data", data)
                            img.put("source", src)
                            userBlocks.put(img)
                        }
                        continue
                    }
                    val fileData = p.optJSONObject("fileData") ?: p.optJSONObject("file_data")
                    if (fileData != null) {
                        var uri = optNonNullString(fileData, "fileUri").trim()
                        if (uri.isEmpty()) uri = optNonNullString(fileData, "file_uri").trim()
                        var mime = optNonNullString(fileData, "mimeType").trim()
                        if (mime.isEmpty()) mime = optNonNullString(fileData, "mime_type").trim()
                        if (uri.isNotEmpty()) {
                            val note = "[Attached file: $uri" + (if (mime.isNotEmpty()) " ($mime)" else "") + "]"
                            val tb = JSONObject().put("type", "text").put("text", note)
                            if (isAssistantTurn) assistantBlocks.put(tb) else userBlocks.put(tb)
                        }
                        continue
                    }
                    val txt = optNonNullString(p, "text")
                    if (txt.isNotEmpty()) {
                        val tb = JSONObject()
                        tb.put("type", "text")
                        tb.put("text", txt)
                        if (isAssistantTurn) {
                            assistantBlocks.put(tb)
                        } else {
                            userBlocks.put(tb)
                        }
                    }
                }
                if (isAssistantTurn) {
                    if (assistantBlocks.length() > 0) {
                        appendAnthropicMessage(anthMessages, "assistant", assistantBlocks)
                    }
                    if (toolResultBlocks.length() > 0) {
                        appendAnthropicMessage(anthMessages, "user", toolResultBlocks)
                    }
                    if (userBlocks.length() > 0) {
                        appendAnthropicMessage(anthMessages, "user", userBlocks)
                    }
                } else {
                    if (assistantBlocks.length() > 0) {
                        appendAnthropicMessage(anthMessages, "assistant", assistantBlocks)
                    }
                    val combinedUser = JSONArray()
                    for (k in 0 until toolResultBlocks.length()) combinedUser.put(toolResultBlocks.get(k))
                    for (k in 0 until userBlocks.length()) combinedUser.put(userBlocks.get(k))
                    if (combinedUser.length() > 0) {
                        appendAnthropicMessage(anthMessages, "user", combinedUser)
                    }
                }
            }
        }
        // Anthropic requires non-empty messages starting with role "user".
        val finalMessages: JSONArray
        if (anthMessages.length() == 0) {
            val fallbackUser = JSONObject()
                .put("role", "user")
                .put("content", JSONArray().put(JSONObject().put("type", "text").put("text", " ")))
            anthMessages.put(fallbackUser)
            finalMessages = anthMessages
        } else if ("user" != anthMessages.optJSONObject(0)?.optString("role", "")) {
            val prefixed = JSONArray()
            prefixed.put(
                JSONObject()
                    .put("role", "user")
                    .put("content", JSONArray().put(JSONObject().put("type", "text").put("text", " ")))
            )
            for (k in 0 until anthMessages.length()) {
                prefixed.put(anthMessages.get(k))
            }
            finalMessages = prefixed
        } else {
            finalMessages = anthMessages
        }
        if (cacheEnabled && finalMessages.length() > 0) {
            val lastIdx = finalMessages.length() - 1
            if (attachCacheControlToLastBlock(finalMessages, lastIdx) && lastIdx >= 1) {
                attachCacheControlToLastBlock(finalMessages, lastIdx - 1)
            }
        }
        out.put("messages", finalMessages)

        // Tools
        val gTools = geminiReq.optJSONArray("tools")
        if (gTools != null) {
            val anthTools = JSONArray()
            for (i in 0 until gTools.length()) {
                val gt = gTools.optJSONObject(i) ?: continue
                val decls = gt.optJSONArray("functionDeclarations") ?: gt.optJSONArray("function_declarations") ?: continue
                for (j in 0 until decls.length()) {
                    val fd = decls.optJSONObject(j) ?: continue
                    val fnName = optNonNullString(fd, "name").trim()
                    if (fnName.isEmpty()) continue
                    val toolObj = JSONObject()
                    toolObj.put("name", fnName)
                    val desc = optNonNullString(fd, "description")
                    if (desc.isNotEmpty()) toolObj.put("description", desc)
                    val params = fd.optJSONObject("parameters") ?: fd.optJSONObject("parametersJsonSchema")
                    if (params != null) {
                        toolObj.put("input_schema", normalizeSchemaTypes(params))
                    } else {
                        val emptySchema = JSONObject()
                        emptySchema.put("type", "object")
                        emptySchema.put("properties", JSONObject())
                        toolObj.put("input_schema", emptySchema)
                    }
                    anthTools.put(toolObj)
                }
            }
            if (anthTools.length() > 0) {
                if (cacheEnabled) {
                    anthTools.optJSONObject(anthTools.length() - 1)?.put("cache_control", epochCacheControl())
                }
                out.put("tools", anthTools)
                val toolCfg = geminiReq.optJSONObject("toolConfig") ?: geminiReq.optJSONObject("tool_config")
                val fcc = toolCfg?.optJSONObject("functionCallingConfig")
                    ?: toolCfg?.optJSONObject("function_calling_config")
                if (fcc != null) {
                    when (optNonNullString(fcc, "mode").trim().uppercase(Locale.US)) {
                        "NONE" -> out.put("tool_choice", JSONObject().put("type", "none"))
                        "AUTO" -> out.put("tool_choice", JSONObject().put("type", "auto"))
                        "ANY" -> {
                            val allowed = fcc.optJSONArray("allowedFunctionNames")
                                ?: fcc.optJSONArray("allowed_function_names")
                            if (allowed != null && allowed.length() == 1) {
                                val onlyFn = allowed.optString(0, "").trim()
                                if (onlyFn.isNotEmpty()) {
                                    out.put(
                                        "tool_choice",
                                        JSONObject().put("type", "tool").put("name", onlyFn)
                                    )
                                } else {
                                    out.put("tool_choice", JSONObject().put("type", "any"))
                                }
                            } else {
                                out.put("tool_choice", JSONObject().put("type", "any"))
                            }
                        }
                    }
                }
                if (out.has("thinking")) {
                    val tc = out.optJSONObject("tool_choice")
                    val tcType = tc?.optString("type", "") ?: ""
                    if (tcType == "any" || tcType == "tool") {
                        out.put("tool_choice", JSONObject().put("type", "auto"))
                    }
                }
            }
        }

        return out
    }

    @Throws(Exception::class)
    private fun appendAnthropicMessage(messages: JSONArray, role: String, newBlocks: JSONArray) {
        if (newBlocks.length() == 0) return
        if (messages.length() > 0) {
            val prev = messages.optJSONObject(messages.length() - 1)
            if (prev != null && role == prev.optString("role")) {
                val prevContent = prev.optJSONArray("content")
                if (prevContent != null) {
                    if ("user" == role) {
                        // Anthropic requires tool_result blocks to precede text/image blocks in a user message.
                        val toolResults = JSONArray()
                        val others = JSONArray()
                        for (i in 0 until prevContent.length()) {
                            val b = prevContent.optJSONObject(i) ?: continue
                            if ("tool_result" == optNonNullString(b, "type")) toolResults.put(b) else others.put(b)
                        }
                        for (i in 0 until newBlocks.length()) {
                            val b = newBlocks.optJSONObject(i) ?: continue
                            if ("tool_result" == optNonNullString(b, "type")) toolResults.put(b) else others.put(b)
                        }
                        val combined = JSONArray()
                        for (i in 0 until toolResults.length()) combined.put(toolResults.get(i))
                        for (i in 0 until others.length()) combined.put(others.get(i))
                        prev.put("content", combined)
                    } else {
                        for (i in 0 until newBlocks.length()) {
                            prevContent.put(newBlocks.get(i))
                        }
                    }
                    return
                }
            }
        }
        val orderedBlocks = if ("user" == role) {
            val toolResults = JSONArray()
            val others = JSONArray()
            for (i in 0 until newBlocks.length()) {
                val b = newBlocks.optJSONObject(i) ?: continue
                if ("tool_result" == optNonNullString(b, "type")) toolResults.put(b) else others.put(b)
            }
            val combined = JSONArray()
            for (i in 0 until toolResults.length()) combined.put(toolResults.get(i))
            for (i in 0 until others.length()) combined.put(others.get(i))
            combined
        } else {
            newBlocks
        }
        val msg = JSONObject()
        msg.put("role", role)
        msg.put("content", orderedBlocks)
        messages.put(msg)
    }

    @Throws(Exception::class)
    private fun buildAnthropicToolCallPart(
        id: String,
        name: String,
        rawJson: String,
        overflowed: Boolean
    ): JSONObject {
        val part = JSONObject()
        if (overflowed) {
            part.put("text", "[Tool call '$name' skipped: arguments exceeded size limit]")
            return part
        }
        val trimmed = rawJson.trim()
        val argsObj = if (trimmed.isEmpty()) JSONObject() else parseStrictToolArgs(trimmed)
        if (argsObj == null) {
            part.put("text", "[Tool call '$name' skipped: malformed JSON arguments from model]")
            return part
        }
        val fc = JSONObject()
        fc.put("id", id)
        fc.put("name", name)
        fc.put("args", argsObj)
        part.put("functionCall", fc)
        return part
    }

    @JvmStatic
    @Throws(Exception::class)
    fun streamAnthropicSseToCloudCode(upstream: InputStream, clientOut: OutputStream) {
        streamAnthropicSseToCloudCode(upstream, clientOut, null, 0, false)
    }

    @JvmStatic
    @Throws(Exception::class)
    internal fun streamAnthropicSseToCloudCode(
        upstream: InputStream,
        clientOut: OutputStream,
        metrics: CloudCodeHybridProxy.StreamMetrics?
    ) {
        streamAnthropicSseToCloudCode(upstream, clientOut, metrics, 0, false)
    }

    @JvmStatic
    @Throws(Exception::class)
    internal fun streamAnthropicSseToCloudCode(
        upstream: InputStream,
        clientOut: OutputStream,
        metrics: CloudCodeHybridProxy.StreamMetrics?,
        approxPromptTokens: Int,
        nativeGenAi: Boolean = false
    ) {
        val writeLock = Any()
        val lastWireWriteMs = AtomicLong(System.currentTimeMillis())
        val streamFinished = AtomicBoolean(false)
        synchronized(writeLock) {
            writeSseHeaders(clientOut, metrics)
            lastWireWriteMs.set(System.currentTimeMillis())
        }

        val keepaliveMs = sseKeepaliveIntervalMs
        val keepaliveFutureRef = AtomicReference<ScheduledFuture<*>?>(null)
        var keepaliveFuture: ScheduledFuture<*>? = null
        if (keepaliveMs > 0L) {
            val pollDelay = maxOf(50L, minOf(keepaliveMs, 2000L))
            keepaliveFuture = SSE_KEEPALIVE_SCHEDULER.scheduleWithFixedDelay({
                if (streamFinished.get()) return@scheduleWithFixedDelay
                val now = System.currentTimeMillis()
                if (now - lastWireWriteMs.get() < keepaliveMs) return@scheduleWithFixedDelay
                synchronized(writeLock) {
                    if (streamFinished.get()) return@scheduleWithFixedDelay
                    if (System.currentTimeMillis() - lastWireWriteMs.get() < keepaliveMs) return@scheduleWithFixedDelay
                    try {
                        CloudCodeHybridProxy.writeHttpChunk(clientOut, SSE_KEEPALIVE_BYTES)
                        lastWireWriteMs.set(System.currentTimeMillis())
                        metrics?.markActivity()
                    } catch (_: IOException) {
                        streamFinished.set(true)
                        keepaliveFutureRef.get()?.cancel(false)
                    }
                }
            }, pollDelay, pollDelay, TimeUnit.MILLISECONDS)
            keepaliveFutureRef.set(keepaliveFuture)
        }

        val toolIds = HashMap<Int, String>()
        val toolNames = TreeMap<Int, String>()
        val toolInputJson = HashMap<Int, StringBuilder>()
        val toolOverflowed = HashSet<Int>()
        val thinkingSigs = HashMap<Int, StringBuilder>()
        var totalToolBlocksSeen = 0
        var inputTokens = 0
        var cacheReadTokens = 0
        var outputTokens = 0
        var approxOutputChars = 0
        var emittedUsage = false

        try {
            BufferedReader(InputStreamReader(upstream, StandardCharsets.UTF_8), SSE_READER_BUFFER_CHARS).use { reader ->
                while (true) {
                    val line = reader.readLine() ?: break
                    if (!line.startsWith("data:")) continue
                    val data = line.substring(5).trim()
                    if (data.isEmpty() || "[DONE]" == data) continue

                    val ev: JSONObject = try {
                        JSONObject(data)
                    } catch (_: Exception) {
                        continue
                    }
                    when (optNonNullString(ev, "type")) {
                        "error" -> {
                            val errObj = ev.optJSONObject("error")
                            val errType = optNonNullString(errObj, "type")
                            val errMsg = optNonNullString(errObj, "message")
                            val detail = when {
                                errMsg.isNotEmpty() -> if (errType.isEmpty()) errMsg else "$errType: $errMsg"
                                errType.isNotEmpty() -> errType
                                else -> "upstream stream error"
                            }
                            throw IOException("Anthropic SSE error: $detail")
                        }
                        "message_start" -> {
                            val msg = ev.optJSONObject("message")
                            val u = msg?.optJSONObject("usage")
                            if (u != null) {
                                val baseIn = u.optInt("input_tokens", 0)
                                val cacheCreate = u.optInt("cache_creation_input_tokens", 0)
                                val cacheRead = u.optInt("cache_read_input_tokens", 0)
                                inputTokens = baseIn + cacheCreate + cacheRead
                                cacheReadTokens = cacheRead
                            }
                        }
                        "content_block_start" -> {
                            val idx = ev.optInt("index", 0)
                            val cb = ev.optJSONObject("content_block")
                            if (cb != null) {
                                when (optNonNullString(cb, "type")) {
                                    "thinking" -> {
                                        val sb = StringBuilder()
                                        val sig = optNonNullString(cb, "signature").trim()
                                        if (sig.isNotEmpty()) sb.append(sig)
                                        thinkingSigs[idx] = sb
                                    }
                                    "redacted_thinking" -> {
                                        val data = optNonNullString(cb, "data").trim()
                                        if (data.isNotEmpty()) {
                                            val p = JSONObject()
                                            p.put("text", "")
                                            p.put("thought", true)
                                            p.put("thoughtSignature", data)
                                            p.put("redactedThinking", true)
                                            synchronized(writeLock) {
                                                writeCloudCodePartsEvent(clientOut, JSONArray().put(p), null, null, metrics, nativeGenAi)
                                                lastWireWriteMs.set(System.currentTimeMillis())
                                            }
                                        }
                                    }
                                    "tool_use" -> {
                                        if (totalToolBlocksSeen < MAX_STREAM_TOOL_CALLS) {
                                            totalToolBlocksSeen++
                                            val cbId = optNonNullString(cb, "id")
                                            toolIds[idx] = if (cbId.isEmpty()) "toolu_$idx" else cbId
                                            toolNames[idx] = optNonNullString(cb, "name")
                                            val initialInput = cb.optJSONObject("input")
                                            val sb = StringBuilder()
                                            if (initialInput != null && initialInput.length() > 0) {
                                                sb.append(initialInput.toString())
                                            }
                                            toolInputJson[idx] = sb
                                        }
                                    }
                                }
                            }
                        }
                        "content_block_delta" -> {
                            val idx = ev.optInt("index", 0)
                            val delta = ev.optJSONObject("delta") ?: continue
                            when (optNonNullString(delta, "type")) {
                                "thinking_delta" -> {
                                    val th = optNonNullString(delta, "thinking")
                                    if (th.isNotEmpty()) {
                                        approxOutputChars += th.length
                                        val p = JSONObject()
                                        p.put("text", th)
                                        p.put("thought", true)
                                        synchronized(writeLock) {
                                            writeCloudCodePartsEvent(clientOut, JSONArray().put(p), null, null, metrics, nativeGenAi)
                                            lastWireWriteMs.set(System.currentTimeMillis())
                                        }
                                    }
                                }
                                "signature_delta" -> {
                                    val sig = optNonNullString(delta, "signature")
                                    if (sig.isNotEmpty()) {
                                        thinkingSigs.getOrPut(idx) { StringBuilder() }.append(sig)
                                    }
                                }
                                "text_delta" -> {
                                    val txt = optNonNullString(delta, "text")
                                    if (txt.isNotEmpty()) {
                                        approxOutputChars += txt.length
                                        val p = JSONObject()
                                        p.put("text", txt)
                                        synchronized(writeLock) {
                                            writeCloudCodePartsEvent(clientOut, JSONArray().put(p), null, null, metrics, nativeGenAi)
                                            lastWireWriteMs.set(System.currentTimeMillis())
                                        }
                                    }
                                }
                                "input_json_delta" -> {
                                    val frag = optNonNullString(delta, "partial_json")
                                    val sb = toolInputJson[idx]
                                    if (sb != null && frag.isNotEmpty() && !toolOverflowed.contains(idx)) {
                                        approxOutputChars += frag.length
                                        if (sb.length + frag.length > MAX_TOOL_ARGS_CHARS) {
                                            toolOverflowed.add(idx)
                                            sb.setLength(0)
                                        } else {
                                            sb.append(frag)
                                        }
                                    }
                                }
                            }
                        }
                        "content_block_stop" -> {
                            val idx = ev.optInt("index", 0)
                            val sigSb = thinkingSigs.remove(idx)
                            if (sigSb != null && sigSb.isNotEmpty()) {
                                val p = JSONObject()
                                p.put("text", "")
                                p.put("thought", true)
                                p.put("thoughtSignature", sigSb.toString())
                                synchronized(writeLock) {
                                    writeCloudCodePartsEvent(clientOut, JSONArray().put(p), null, null, metrics, nativeGenAi)
                                    lastWireWriteMs.set(System.currentTimeMillis())
                                }
                            }
                            if (toolNames.containsKey(idx)) {
                                val name = toolNames.remove(idx) ?: ""
                                val id = toolIds.remove(idx) ?: "toolu_$idx"
                                val sb = toolInputJson.remove(idx)
                                val overflowed = toolOverflowed.remove(idx)
                                val rawJson = sb?.toString() ?: ""
                                val p = buildAnthropicToolCallPart(id, name, rawJson, overflowed)
                                synchronized(writeLock) {
                                    writeCloudCodePartsEvent(clientOut, JSONArray().put(p), null, null, metrics, nativeGenAi)
                                    lastWireWriteMs.set(System.currentTimeMillis())
                                }
                            }
                        }
                        "message_delta" -> {
                            val delta = ev.optJSONObject("delta")
                            val usage = ev.optJSONObject("usage")
                            if (usage != null) {
                                if (usage.has("input_tokens") ||
                                    usage.has("cache_creation_input_tokens") ||
                                    usage.has("cache_read_input_tokens")
                                ) {
                                    val deltaIn = usage.optInt("input_tokens", 0) +
                                        usage.optInt("cache_creation_input_tokens", 0) +
                                        usage.optInt("cache_read_input_tokens", 0)
                                    if (deltaIn > inputTokens) {
                                        inputTokens = deltaIn
                                    }
                                    val deltaCacheRead = usage.optInt("cache_read_input_tokens", 0)
                                    if (deltaCacheRead > cacheReadTokens) {
                                        cacheReadTokens = deltaCacheRead
                                    }
                                }
                                outputTokens = usage.optInt("output_tokens", outputTokens)
                            }
                            val stopReason = if (delta != null) optNonNullString(delta, "stop_reason") else ""
                            if (stopReason.isNotEmpty() && "null" != stopReason) {
                                // Flush any still-open tool blocks BEFORE emitting terminal finishReason.
                                if (toolNames.isNotEmpty()) {
                                    val pendingParts = JSONArray()
                                    for ((idx, name) in toolNames) {
                                        val id = toolIds[idx] ?: "toolu_$idx"
                                        val rawJson = toolInputJson[idx]?.toString() ?: ""
                                        pendingParts.put(
                                            buildAnthropicToolCallPart(id, name, rawJson, toolOverflowed.contains(idx))
                                        )
                                    }
                                    toolNames.clear()
                                    toolIds.clear()
                                    toolInputJson.clear()
                                    toolOverflowed.clear()
                                    if (pendingParts.length() > 0) {
                                        synchronized(writeLock) {
                                            writeCloudCodePartsEvent(clientOut, pendingParts, null, null, metrics, nativeGenAi)
                                            lastWireWriteMs.set(System.currentTimeMillis())
                                        }
                                    }
                                }
                                val effIn = if (inputTokens > 0) inputTokens else approxPromptTokens
                                val effOut = if (outputTokens > 0) {
                                    outputTokens
                                } else if (approxOutputChars > 0) {
                                    maxOf(1, (approxOutputChars + 3) / 4)
                                } else {
                                    0
                                }
                                var uObj: JSONObject? = null
                                if (effIn > 0 || effOut > 0) {
                                    uObj = JSONObject()
                                    uObj.put("prompt_tokens", effIn)
                                    uObj.put("completion_tokens", effOut)
                                    uObj.put("total_tokens", effIn + effOut)
                                    if (cacheReadTokens > 0) {
                                        uObj.put("cached_content_tokens", cacheReadTokens)
                                    }
                                    emittedUsage = true
                                }
                                synchronized(writeLock) {
                                    writeCloudCodePartsEvent(
                                        clientOut, JSONArray(), mapAnthropicStopReason(stopReason), uObj, metrics, nativeGenAi
                                    )
                                    lastWireWriteMs.set(System.currentTimeMillis())
                                }
                            }
                        }
                    }
                }
            }
            if (toolNames.isNotEmpty()) {
                val pendingParts = JSONArray()
                for ((idx, name) in toolNames) {
                    val id = toolIds[idx] ?: "toolu_$idx"
                    val rawJson = toolInputJson[idx]?.toString() ?: ""
                    pendingParts.put(
                        buildAnthropicToolCallPart(id, name, rawJson, toolOverflowed.contains(idx))
                    )
                }
                if (pendingParts.length() > 0) {
                    synchronized(writeLock) {
                        writeCloudCodePartsEvent(clientOut, pendingParts, null, null, metrics, nativeGenAi)
                        lastWireWriteMs.set(System.currentTimeMillis())
                    }
                }
            }
            if (!emittedUsage && (inputTokens > 0 || outputTokens > 0 || approxPromptTokens > 0)) {
                val effIn = if (inputTokens > 0) inputTokens else approxPromptTokens
                val effOut = if (outputTokens > 0) {
                    outputTokens
                } else if (approxOutputChars > 0) {
                    maxOf(1, (approxOutputChars + 3) / 4)
                } else {
                    0
                }
                val uObj = JSONObject()
                uObj.put("prompt_tokens", effIn)
                uObj.put("completion_tokens", effOut)
                uObj.put("total_tokens", effIn + effOut)
                if (cacheReadTokens > 0) {
                    uObj.put("cached_content_tokens", cacheReadTokens)
                }
                val resp = JSONObject()
                resp.put("usageMetadata", openAiUsageToGemini(uObj))
                synchronized(writeLock) {
                    writeCloudCodeSseEvent(clientOut, resp, metrics, nativeGenAi)
                    lastWireWriteMs.set(System.currentTimeMillis())
                }
            }
            synchronized(writeLock) {
                streamFinished.set(true)
                CloudCodeHybridProxy.writeHttpChunkTerminator(clientOut)
            }
        } finally {
            streamFinished.set(true)
            keepaliveFuture?.cancel(false)
        }
    }

    @JvmStatic
    @Throws(Exception::class)
    fun convertAnthropicJsonToCloudCode(anthResp: JSONObject): JSONObject {
        return convertAnthropicJsonToCloudCode(anthResp, 0)
    }

    @JvmStatic
    @Throws(Exception::class)
    internal fun convertAnthropicJsonToCloudCode(anthResp: JSONObject, approxPromptTokens: Int): JSONObject {
        val parts = JSONArray()
        var approxOutputChars = 0
        val content = anthResp.optJSONArray("content")
        if (content != null) {
            for (i in 0 until content.length()) {
                val b = content.optJSONObject(i) ?: continue
                when (optNonNullString(b, "type")) {
                    "thinking" -> {
                        val th = optNonNullString(b, "thinking")
                        val sig = optNonNullString(b, "signature").trim()
                        if (th.isNotEmpty() || sig.isNotEmpty()) {
                            approxOutputChars += th.length
                            val p = JSONObject()
                            p.put("text", th)
                            p.put("thought", true)
                            if (sig.isNotEmpty()) p.put("thoughtSignature", sig)
                            parts.put(p)
                        }
                    }
                    "redacted_thinking" -> {
                        val data = optNonNullString(b, "data").trim()
                        if (data.isNotEmpty()) {
                            val p = JSONObject()
                            p.put("text", "")
                            p.put("thought", true)
                            p.put("thoughtSignature", data)
                            p.put("redactedThinking", true)
                            parts.put(p)
                        }
                    }
                    "text" -> {
                        val txt = optNonNullString(b, "text")
                        if (txt.isNotEmpty()) {
                            approxOutputChars += txt.length
                            val p = JSONObject()
                            p.put("text", txt)
                            parts.put(p)
                        }
                    }
                    "tool_use" -> {
                        val inputObj = b.optJSONObject("input") ?: JSONObject()
                        approxOutputChars += inputObj.toString().length
                        val fc = JSONObject()
                        val id = optNonNullString(b, "id")
                        fc.put("id", if (id.isEmpty()) "toolu_$i" else id)
                        fc.put("name", optNonNullString(b, "name"))
                        fc.put("args", inputObj)
                        val p = JSONObject()
                        p.put("functionCall", fc)
                        parts.put(p)
                    }
                }
            }
        }
        val usage = anthResp.optJSONObject("usage")
        var normUsage: JSONObject? = null
        if (usage != null) {
            val baseIn = usage.optInt("input_tokens", 0)
            val cacheCreate = usage.optInt("cache_creation_input_tokens", 0)
            val cacheRead = usage.optInt("cache_read_input_tokens", 0)
            var inTok = baseIn + cacheCreate + cacheRead
            var outTok = usage.optInt("output_tokens", 0)
            if (inTok <= 0 && outTok <= 0) {
                if (approxPromptTokens > 0) {
                    inTok = approxPromptTokens
                    outTok = if (approxOutputChars > 0) maxOf(1, (approxOutputChars + 3) / 4) else 0
                }
            } else if (inTok <= 0 && approxPromptTokens > 0) {
                inTok = approxPromptTokens
            }
            if (inTok > 0 || outTok > 0) {
                normUsage = JSONObject()
                normUsage.put("prompt_tokens", inTok)
                normUsage.put("completion_tokens", outTok)
                normUsage.put("total_tokens", inTok + outTok)
                if (cacheRead > 0) {
                    normUsage.put("cached_content_tokens", cacheRead)
                }
            }
        } else if (approxPromptTokens > 0) {
            val estOut = if (approxOutputChars > 0) maxOf(1, (approxOutputChars + 3) / 4) else 0
            normUsage = JSONObject()
            normUsage.put("prompt_tokens", approxPromptTokens)
            normUsage.put("completion_tokens", estOut)
            normUsage.put("total_tokens", approxPromptTokens + estOut)
        }
        val rawStop = optNonNullString(anthResp, "stop_reason")
        val finish = mapAnthropicStopReason(if (rawStop.isEmpty()) "end_turn" else rawStop)
        val inner = buildCloudCodeResponseObject(parts, finish, normUsage)
        val wrapper = JSONObject()
        wrapper.put("response", inner)
        return wrapper
    }

    // -------------------------------------------------------------------------
    // Native GenAI SSE -> CloudCode SSE
    // -------------------------------------------------------------------------

    @JvmStatic
    @Throws(Exception::class)
    fun wrapGenAiSseToCloudCode(upstream: InputStream, clientOut: OutputStream) {
        wrapGenAiSseToCloudCode(upstream, clientOut, null)
    }

    @JvmStatic
    @Throws(Exception::class)
    internal fun wrapGenAiSseToCloudCode(
        upstream: InputStream,
        clientOut: OutputStream,
        metrics: CloudCodeHybridProxy.StreamMetrics?,
        nativeGenAi: Boolean = false
    ) {
        writeSseHeaders(clientOut, metrics)
        BufferedReader(InputStreamReader(upstream, StandardCharsets.UTF_8), SSE_READER_BUFFER_CHARS).use { reader ->
            while (true) {
                val line = reader.readLine() ?: break
                if (!line.startsWith("data:")) continue
                val data = line.substring(5).trim()
                if (data.isEmpty() || "[DONE]" == data) continue
                val genResp: JSONObject = try {
                    JSONObject(data)
                } catch (_: Exception) {
                    continue
                }
                writeCloudCodeSseEvent(clientOut, genResp, metrics, nativeGenAi)
            }
        }
        CloudCodeHybridProxy.writeHttpChunkTerminator(clientOut)
    }

    // -------------------------------------------------------------------------
    // Shared CloudCode Response Builders
    // -------------------------------------------------------------------------

    @Throws(Exception::class)
    private fun writeSseHeaders(clientOut: OutputStream, metrics: CloudCodeHybridProxy.StreamMetrics?) {
        clientOut.write(SSE_HEADERS_BYTES)
        clientOut.flush()
        metrics?.markActivity()
    }

    @Throws(Exception::class)
    private fun writeCloudCodePartsEvent(
        clientOut: OutputStream,
        parts: JSONArray?,
        finishReason: String?,
        openAiUsage: JSONObject?,
        metrics: CloudCodeHybridProxy.StreamMetrics?,
        nativeGenAi: Boolean = false
    ) {
        val inner = buildCloudCodeResponseObject(parts, finishReason, openAiUsage)
        writeCloudCodeSseEvent(clientOut, inner, metrics, nativeGenAi)
    }

    @Throws(Exception::class)
    private fun writeCloudCodeSseEvent(
        clientOut: OutputStream,
        innerResponse: JSONObject,
        metrics: CloudCodeHybridProxy.StreamMetrics?,
        nativeGenAi: Boolean = false
    ) {
        val innerStr = innerResponse.toString()
        val sb = if (nativeGenAi) {
            StringBuilder(innerStr.length + 14)
        } else {
            StringBuilder(innerStr.length + 24)
        }
        if (nativeGenAi) {
            sb.append("data: ").append(innerStr).append("\n\n")
        } else {
            sb.append("data: {\"response\":").append(innerStr).append("}\n\n")
        }
        val bytes = sb.toString().toByteArray(StandardCharsets.UTF_8)
        CloudCodeHybridProxy.writeHttpChunk(clientOut, bytes)
        metrics?.recordChunk(bytes.size)
    }

    @Throws(Exception::class)
    private fun buildCloudCodeResponseObject(
        parts: JSONArray?,
        finishReason: String?,
        usage: JSONObject?
    ): JSONObject {
        val resp = JSONObject()
        val cands = JSONArray()
        val cand = JSONObject()
        cand.put("index", 0)
        val content = JSONObject()
        content.put("role", "model")
        content.put("parts", parts ?: JSONArray())
        cand.put("content", content)
        if (!finishReason.isNullOrEmpty()) {
            cand.put("finishReason", finishReason)
        }
        cands.put(cand)
        resp.put("candidates", cands)
        if (usage != null) {
            resp.put("usageMetadata", openAiUsageToGemini(usage))
        }
        return resp
    }

    @Throws(Exception::class)
    private fun openAiUsageToGemini(usage: JSONObject): JSONObject {
        val um = JSONObject()
        val prompt = usage.optInt("prompt_tokens", usage.optInt("input_tokens", 0))
        val comp = usage.optInt("completion_tokens", usage.optInt("output_tokens", 0))
        val total = usage.optInt("total_tokens", prompt + comp)
        um.put("promptTokenCount", prompt)
        um.put("candidatesTokenCount", comp)
        um.put("totalTokenCount", total)
        val cached = extractCachedTokensFromUsage(usage)
        if (cached > 0) {
            um.put("cachedContentTokenCount", cached)
        }
        return um
    }

    @JvmStatic
    internal fun extractCachedTokensFromUsage(usage: JSONObject?): Int {
        if (usage == null) return 0
        for (detailKey in arrayOf("inputTokenDetails", "input_tokens_details", "prompt_tokens_details", "promptTokensDetails")) {
            val details = usage.optJSONObject(detailKey) ?: continue
            for (key in arrayOf("cacheReadTokens", "cache_read_tokens", "cachedInputTokens", "cached_input_tokens", "cached_tokens", "cachedTokens")) {
                val v = details.optInt(key, 0)
                if (v > 0) return v
            }
        }
        val raw = usage.optJSONObject("raw")
        if (raw != null) {
            for (key in arrayOf("prompt_cache_hit_tokens", "cache_read_input_tokens", "cached_tokens", "cacheReadTokens")) {
                val v = raw.optInt(key, 0)
                if (v > 0) return v
            }
        }
        for (key in arrayOf(
            "cacheReadTokens", "cache_read_input_tokens", "cache_read_tokens",
            "cachedInputTokens", "cached_input_tokens", "cachedTokens", "cached_tokens",
            "prompt_cache_hit_tokens", "cached_content_tokens", "cachedContentTokenCount"
        )) {
            val v = usage.optInt(key, 0)
            if (v > 0) return v
        }
        return 0
    }

    private fun mapOpenAiFinishReason(reason: String): String {
        return when (reason) {
            "length" -> "MAX_TOKENS"
            "content_filter" -> "SAFETY"
            else -> "STOP"
        }
    }

    private fun mapAnthropicStopReason(reason: String): String {
        return if ("max_tokens" == reason) "MAX_TOKENS" else "STOP"
    }

    // -------------------------------------------------------------------------
    // CommandCode (/v1/generate NDJSON) <-> Gemini / CloudCode Translation
    // -------------------------------------------------------------------------

    @JvmStatic
    fun geminiToCommandCodeRequest(
        geminiReq: JSONObject,
        actualModelId: String,
        reasoningEffort: String?
    ): JSONObject {
        var systemText = ""
        val sysInst = geminiReq.optJSONObject("systemInstruction")
            ?: geminiReq.optJSONObject("system_instruction")
        if (sysInst != null) {
            val sb = StringBuilder()
            val parts = sysInst.optJSONArray("parts")
            if (parts != null) {
                for (i in 0 until parts.length()) {
                    val t = parts.optJSONObject(i)?.optString("text", "") ?: ""
                    if (t.isNotEmpty()) {
                        if (sb.isNotEmpty()) sb.append('\n')
                        sb.append(t)
                    }
                }
            }
            systemText = sb.toString()
        }

        val wireMessages = JSONArray()
        val contents = geminiReq.optJSONArray("contents")
        val toolNameById = HashMap<String, String>()
        val pendingCallIdsByName = HashMap<String, ArrayDeque<String>>()
        val lastSeenCallIdByName = HashMap<String, String>()
        var callSeq = 0

        fun buildToolResult(fr: JSONObject): JSONObject {
            var name = optNonNullString(fr, "name").trim()
            var callId = optNonNullString(fr, "id").trim()
            if (callId.isEmpty()) {
                val q = pendingCallIdsByName[name]
                val pulled = if (q != null && q.isNotEmpty()) q.pollFirst() else lastSeenCallIdByName[name]
                callId = sanitizeToolCallId(pulled, "call_${name.ifEmpty { "tool" }}", ++callSeq)
            } else {
                callId = sanitizeToolCallId(callId, "call_${name.ifEmpty { "tool" }}", ++callSeq)
                pendingCallIdsByName[name]?.remove(callId)
            }
            if (name.isEmpty()) {
                name = toolNameById[callId].orEmpty()
            }
            if (name.isEmpty()) name = "unknown"
            val respObj = fr.opt("response")
            val respStr = if (respObj != null && respObj !== JSONObject.NULL) respObj.toString() else ""
            return JSONObject()
                .put("type", "tool-result")
                .put("toolCallId", callId)
                .put("toolName", name)
                .put("output", JSONObject().put("type", "text").put("value", respStr))
        }

        if (contents != null) {
            for (i in 0 until contents.length()) {
                val c = contents.optJSONObject(i) ?: continue
                val role = c.optString("role", "user").lowercase(Locale.US)
                val parts = c.optJSONArray("parts") ?: continue
                if ("model" == role || "assistant" == role) {
                    val outParts = JSONArray()
                    val toolParts = JSONArray()
                    for (j in 0 until parts.length()) {
                        val p = parts.optJSONObject(j) ?: continue
                        if (p.optBoolean("thought", false)) {
                            val txt = optNonNullString(p, "text")
                            if (txt.isNotBlank()) {
                                outParts.put(JSONObject().put("type", "reasoning").put("text", txt))
                            }
                            continue
                        }
                        val fr = p.optJSONObject("functionResponse") ?: p.optJSONObject("function_response")
                        if (fr != null) {
                            toolParts.put(buildToolResult(fr))
                            continue
                        }
                        if (p.has("text")) {
                            val txt = optNonNullString(p, "text")
                            if (txt.isNotEmpty()) {
                                outParts.put(JSONObject().put("type", "text").put("text", txt))
                            }
                        }
                        val fc = p.optJSONObject("functionCall") ?: p.optJSONObject("function_call")
                        if (fc != null) {
                            val name = optNonNullString(fc, "name").trim()
                            if (name.isEmpty()) continue
                            val callId = sanitizeToolCallId(optNonNullString(fc, "id"), "call_$name", ++callSeq)
                            toolNameById[callId] = name
                            pendingCallIdsByName.getOrPut(name) { ArrayDeque() }.addLast(callId)
                            lastSeenCallIdByName[name] = callId
                            var input = fc.optJSONObject("args")
                            if (input == null && fc.opt("args") is String) {
                                input = parseStrictToolArgs(fc.opt("args") as String)
                            }
                            outParts.put(
                                JSONObject()
                                    .put("type", "tool-call")
                                    .put("toolCallId", callId)
                                    .put("toolName", name)
                                    .put("input", input ?: JSONObject())
                            )
                        }
                    }
                    if (outParts.length() > 0) {
                        wireMessages.put(JSONObject().put("role", "assistant").put("content", outParts))
                    }
                    if (toolParts.length() > 0) {
                        wireMessages.put(JSONObject().put("role", "tool").put("content", toolParts))
                    }
                    continue
                }

                val toolParts = JSONArray()
                val userParts = JSONArray()
                for (j in 0 until parts.length()) {
                    val p = parts.optJSONObject(j) ?: continue
                    val fr = p.optJSONObject("functionResponse") ?: p.optJSONObject("function_response")
                    if (fr != null) {
                        toolParts.put(buildToolResult(fr))
                        continue
                    }
                    if (p.has("text")) {
                        val txt = optNonNullString(p, "text")
                        if (txt.isNotEmpty()) {
                            userParts.put(JSONObject().put("type", "text").put("text", txt))
                        }
                    }
                    val inline = p.optJSONObject("inlineData") ?: p.optJSONObject("inline_data")
                    if (inline != null) {
                        var mime = optNonNullString(inline, "mimeType")
                        if (mime.isEmpty()) mime = optNonNullString(inline, "mime_type")
                        val data = optNonNullString(inline, "data")
                        if (mime.isNotEmpty() && data.isNotEmpty()) {
                            userParts.put(
                                JSONObject()
                                    .put("type", "image")
                                    .put("image", "data:$mime;base64,$data")
                                    .put("mimeType", mime)
                            )
                        }
                    }
                }
                if (toolParts.length() > 0) {
                    wireMessages.put(JSONObject().put("role", "tool").put("content", toolParts))
                }
                if (userParts.length() > 0) {
                    wireMessages.put(JSONObject().put("role", "user").put("content", userParts))
                }
            }
        }

        val wireTools = JSONArray()
        val tools = geminiReq.optJSONArray("tools")
        if (tools != null) {
            for (i in 0 until tools.length()) {
                val gt = tools.optJSONObject(i) ?: continue
                val decls = gt.optJSONArray("functionDeclarations")
                    ?: gt.optJSONArray("function_declarations")
                    ?: continue
                for (j in 0 until decls.length()) {
                    val fd = decls.optJSONObject(j) ?: continue
                    val name = fd.optString("name", "")
                    if (name.isEmpty()) continue
                    val rawSchema = fd.optJSONObject("parameters")
                        ?: fd.optJSONObject("parametersJsonSchema")
                    val schema = if (rawSchema != null) {
                        normalizeSchemaTypes(rawSchema)
                    } else {
                        JSONObject().put("type", "object").put("properties", JSONObject())
                    }
                    wireTools.put(
                        JSONObject()
                            .put("name", name)
                            .put("description", fd.optString("description", ""))
                            .put("input_schema", schema)
                    )
                }
            }
        }

        val genCfg = geminiReq.optJSONObject("generationConfig")
            ?: geminiReq.optJSONObject("generation_config")
        var maxTokens = 64000
        if (genCfg != null && genCfg.has("maxOutputTokens")) {
            val mt = genCfg.optInt("maxOutputTokens", 0)
            if (mt > 0) maxTokens = mt.coerceAtMost(65536)
        }

        val params = JSONObject()
            .put("model", actualModelId)
            .put("messages", wireMessages)
            .put("tools", wireTools)
            .put("system", systemText)
            .put("max_tokens", maxTokens)
            .put("stream", true)
        if (genCfg != null && genCfg.has("temperature")) {
            params.put("temperature", genCfg.optDouble("temperature"))
        }
        val topP = if (genCfg != null && genCfg.has("topP") && !genCfg.isNull("topP")) {
            genCfg.optDouble("topP")
        } else if (genCfg != null && genCfg.has("top_p") && !genCfg.isNull("top_p")) {
            genCfg.optDouble("top_p")
        } else {
            Double.NaN
        }
        if (topP.isFinite()) {
            params.put("top_p", topP)
        }
        if (genCfg != null) {
            val stops = genCfg.optJSONArray("stopSequences") ?: genCfg.optJSONArray("stop_sequences")
            if (stops != null && stops.length() > 0) params.put("stop", stops)
        }
        val ccToolChoice = mapGeminiToolChoice(geminiReq)
        if (ccToolChoice != null) {
            when (ccToolChoice.optString("type", "")) {
                "none" -> params.put("tool_choice", "none")
                "auto" -> params.put("tool_choice", "auto")
                "any" -> params.put("tool_choice", "required")
                "tool" -> {
                    val fnName = ccToolChoice.optString("name", "").trim()
                    if (fnName.isNotEmpty()) {
                        params.put("tool_choice", JSONObject().put("type", "function").put("function", JSONObject().put("name", fnName)))
                    }
                }
            }
        }
        if (genCfg != null) {
            var respMime = optNonNullString(genCfg, "responseMimeType").trim()
            if (respMime.isEmpty()) respMime = optNonNullString(genCfg, "response_mime_type").trim()
            if ("application/json".equals(respMime, ignoreCase = true)) {
                val respSchema = genCfg.optJSONObject("responseSchema") ?: genCfg.optJSONObject("response_schema")
                val respFmt = JSONObject()
                if (respSchema != null) {
                    respFmt.put("type", "json_schema")
                    respFmt.put("json_schema", JSONObject().put("name", "response").put("schema", normalizeSchemaTypes(respSchema)))
                } else {
                    respFmt.put("type", "json_object")
                }
                params.put("response_format", respFmt)
            }
        }
        val eff = reasoningEffort?.trim()?.lowercase(Locale.US).orEmpty()
        if (eff.isNotEmpty()) {
            params.put("reasoning_effort", if (eff == "none") "off" else eff)
        }

        val dateStr = SimpleDateFormat("yyyy-MM-dd", Locale.US).apply {
            timeZone = TimeZone.getTimeZone("UTC")
        }.format(Date())
        val config = JSONObject()
            .put("workingDir", "")
            .put("date", dateStr)
            .put("environment", "android")
            .put("structure", JSONArray())
            .put("isGitRepo", false)
            .put("currentBranch", "")
            .put("mainBranch", "")
            .put("gitStatus", "")
            .put("recentCommits", JSONArray())

        return JSONObject()
            .put("config", config)
            .put("memory", JSONObject.NULL)
            .put("taste", JSONObject.NULL)
            .put("skills", JSONObject.NULL)
            .put("permissionMode", "standard")
            .put("params", params)
    }

    private fun mapCommandCodeFinishReason(raw: String): String {
        return when (raw.trim().lowercase(Locale.US)) {
            "length", "max_tokens" -> "MAX_TOKENS"
            "refusal", "content_filter" -> "SAFETY"
            else -> "STOP"
        }
    }

    internal fun streamCommandCodeNdjsonToCloudCode(
        upstream: InputStream,
        clientOut: OutputStream,
        metrics: CloudCodeHybridProxy.StreamMetrics?,
        approxPromptTokens: Int,
        nativeGenAi: Boolean = false
    ) {
        val reader = BufferedReader(InputStreamReader(upstream, StandardCharsets.UTF_8), 16 * 1024)
        var promptTokens = approxPromptTokens
        var outputTokens = 0
        var cachedTokens = 0
        var finishReason = "STOP"
        var sawFinish = false
        var hasOutput = false
        var headersWritten = false
        var sawNonWhitespaceReasoning = false
        val leadingReasoningWs = StringBuilder()

        fun ensureHeaders() {
            if (!headersWritten) {
                writeSseHeaders(clientOut, metrics)
                headersWritten = true
            }
        }

        fun emitWrapper(obj: JSONObject) {
            ensureHeaders()
            val payload = if (nativeGenAi && obj.has("response")) {
                obj.optJSONObject("response") ?: obj
            } else {
                obj
            }
            val line = "data: $payload\n\n".toByteArray(StandardCharsets.UTF_8)
            CloudCodeHybridProxy.writeHttpChunk(clientOut, line)
            metrics?.recordChunk(line.size)
        }

        fun resetReasoningBuffer() {
            sawNonWhitespaceReasoning = false
            leadingReasoningWs.setLength(0)
        }

        while (true) {
            val rawLine = reader.readLine() ?: break
            val line = rawLine.trim()
            if (line.isEmpty()) continue
            val ev = try {
                JSONObject(line)
            } catch (_: Exception) {
                continue
            }
            when (ev.optString("type", "")) {
                "text-delta" -> {
                    val txt = ev.optString("text", "")
                    if (txt.isEmpty()) continue
                    resetReasoningBuffer()
                    hasOutput = true
                    emitWrapper(
                        JSONObject().put(
                            "response",
                            JSONObject().put(
                                "candidates",
                                JSONArray().put(
                                    JSONObject().put("index", 0).put(
                                        "content",
                                        JSONObject().put("role", "model").put(
                                            "parts",
                                            JSONArray().put(JSONObject().put("text", txt))
                                        )
                                    )
                                )
                            )
                        )
                    )
                }
                "reasoning-start", "reasoning-end" -> {
                    resetReasoningBuffer()
                }
                "reasoning-delta" -> {
                    val txt = ev.optString("text", "")
                    if (txt.isEmpty()) continue
                    val outTxt: String
                    if (!sawNonWhitespaceReasoning) {
                        if (txt.isBlank()) {
                            if (leadingReasoningWs.length < 256) {
                                leadingReasoningWs.append(txt)
                            }
                            continue
                        }
                        sawNonWhitespaceReasoning = true
                        outTxt = if (leadingReasoningWs.isNotEmpty()) {
                            val combined = leadingReasoningWs.toString() + txt
                            leadingReasoningWs.setLength(0)
                            combined
                        } else {
                            txt
                        }
                    } else {
                        outTxt = txt
                    }
                    hasOutput = true
                    emitWrapper(
                        JSONObject().put(
                            "response",
                            JSONObject().put(
                                "candidates",
                                JSONArray().put(
                                    JSONObject().put("index", 0).put(
                                        "content",
                                        JSONObject().put("role", "model").put(
                                            "parts",
                                            JSONArray().put(JSONObject().put("text", outTxt).put("thought", true))
                                        )
                                    )
                                )
                            )
                        )
                    )
                }
                "tool-call" -> {
                    val toolName = ev.optString("toolName", "")
                    if (toolName.isEmpty()) continue
                    resetReasoningBuffer()
                    val callId = ev.optString("toolCallId", "")
                    val rawArgs = ev.opt("input") ?: ev.opt("args")
                    val argsObj = when (rawArgs) {
                        is JSONObject -> rawArgs
                        is String -> try {
                            JSONObject(rawArgs)
                        } catch (_: Exception) {
                            JSONObject()
                        }
                        else -> JSONObject()
                    }
                    val fc = JSONObject().put("name", toolName).put("args", argsObj)
                    if (callId.isNotEmpty()) fc.put("id", callId)
                    hasOutput = true
                    emitWrapper(
                        JSONObject().put(
                            "response",
                            JSONObject().put(
                                "candidates",
                                JSONArray().put(
                                    JSONObject().put("index", 0).put(
                                        "content",
                                        JSONObject().put("role", "model").put(
                                            "parts",
                                            JSONArray().put(JSONObject().put("functionCall", fc))
                                        )
                                    )
                                )
                            )
                        )
                    )
                }
                "finish" -> {
                    sawFinish = true
                    val rawReason = ev.optString("rawFinishReason", "").ifBlank { ev.optString("finishReason", "") }
                    finishReason = mapCommandCodeFinishReason(rawReason)
                    val total = ev.optJSONObject("totalUsage")
                    if (total != null) {
                        val inTok = total.optInt("inputTokens", 0)
                        val outTok = total.optInt("outputTokens", 0)
                        if (inTok > 0) promptTokens = inTok
                        if (outTok > 0) outputTokens = outTok
                        val caTok = extractCachedTokensFromUsage(total)
                        if (caTok > 0) cachedTokens = caTok
                    }
                }
                "error" -> {
                    val errObj = ev.optJSONObject("error")
                    val msg = errObj?.optString("message", "").orEmpty()
                        .ifBlank { ev.optString("error", "CommandCode stream error") }
                    if (!headersWritten) {
                        throw IOException(msg)
                    }
                    val errPayload = JSONObject().put(
                        "error",
                        JSONObject().put("code", 502).put("message", msg)
                    )
                    emitWrapper(errPayload)
                    CloudCodeHybridProxy.writeHttpChunkTerminator(clientOut)
                    return
                }
                "abort" -> {
                    sawFinish = true
                    finishReason = "STOP"
                }
            }
        }

        if (!headersWritten && !sawFinish && !hasOutput) {
            throw IOException("CommandCode returned an empty response stream")
        }
        if (sawFinish || hasOutput) {
            val usageMetadata = JSONObject()
                .put("promptTokenCount", promptTokens)
                .put("candidatesTokenCount", outputTokens)
                .put("totalTokenCount", promptTokens + outputTokens)
            if (cachedTokens > 0) usageMetadata.put("cachedContentTokenCount", cachedTokens)
            emitWrapper(
                JSONObject().put(
                    "response",
                    JSONObject()
                        .put(
                            "candidates",
                            JSONArray().put(
                                JSONObject().put("index", 0).put("finishReason", finishReason)
                            )
                        )
                        .put("usageMetadata", usageMetadata)
                )
            )
        }
        CloudCodeHybridProxy.writeHttpChunkTerminator(clientOut)
    }

    @JvmStatic
    fun convertCommandCodeNdjsonToCloudCode(ndjson: String, approxPromptTokens: Int): JSONObject {
        val parts = JSONArray()
        val textBuf = StringBuilder()
        val thoughtBuf = StringBuilder()
        var promptTokens = approxPromptTokens
        var outputTokens = 0
        var cachedTokens = 0
        var finishReason = "STOP"

        fun flushThought() {
            if (thoughtBuf.toString().isNotBlank()) {
                parts.put(JSONObject().put("text", thoughtBuf.toString()).put("thought", true))
            }
            thoughtBuf.setLength(0)
        }
        fun flushText() {
            if (textBuf.isNotEmpty()) {
                parts.put(JSONObject().put("text", textBuf.toString()))
                textBuf.setLength(0)
            }
        }

        for (rawLine in ndjson.split("\n")) {
            val line = rawLine.trim()
            if (line.isEmpty()) continue
            val ev = try {
                JSONObject(line)
            } catch (_: Exception) {
                continue
            }
            when (ev.optString("type", "")) {
                "reasoning-delta" -> {
                    flushText()
                    thoughtBuf.append(ev.optString("text", ""))
                }
                "text-delta" -> {
                    flushThought()
                    textBuf.append(ev.optString("text", ""))
                }
                "tool-call" -> {
                    flushThought()
                    flushText()
                    val toolName = ev.optString("toolName", "")
                    if (toolName.isNotEmpty()) {
                        val rawArgs = ev.opt("input") ?: ev.opt("args")
                        val argsObj = when (rawArgs) {
                            is JSONObject -> rawArgs
                            is String -> try {
                                JSONObject(rawArgs)
                            } catch (_: Exception) {
                                JSONObject()
                            }
                            else -> JSONObject()
                        }
                        val fc = JSONObject().put("name", toolName).put("args", argsObj)
                        val callId = ev.optString("toolCallId", "")
                        if (callId.isNotEmpty()) fc.put("id", callId)
                        parts.put(JSONObject().put("functionCall", fc))
                    }
                }
                "finish" -> {
                    val rawReason = ev.optString("rawFinishReason", "").ifBlank { ev.optString("finishReason", "") }
                    finishReason = mapCommandCodeFinishReason(rawReason)
                    val total = ev.optJSONObject("totalUsage")
                    if (total != null) {
                        val inTok = total.optInt("inputTokens", 0)
                        val outTok = total.optInt("outputTokens", 0)
                        if (inTok > 0) promptTokens = inTok
                        if (outTok > 0) outputTokens = outTok
                        val caTok = extractCachedTokensFromUsage(total)
                        if (caTok > 0) cachedTokens = caTok
                    }
                }
            }
        }
        flushThought()
        flushText()
        val usageMetadata = JSONObject()
            .put("promptTokenCount", promptTokens)
            .put("candidatesTokenCount", outputTokens)
            .put("totalTokenCount", promptTokens + outputTokens)
        if (cachedTokens > 0) usageMetadata.put("cachedContentTokenCount", cachedTokens)

        return JSONObject().put(
            "response",
            JSONObject()
                .put(
                    "candidates",
                    JSONArray().put(
                        JSONObject()
                            .put("index", 0)
                            .put("finishReason", finishReason)
                            .put("content", JSONObject().put("role", "model").put("parts", parts))
                    )
                )
                .put("usageMetadata", usageMetadata)
        )
    }

    // -------------------------------------------------------------------------
    // Repeated Invalid Tool-Call Loop Detection
    // -------------------------------------------------------------------------

    internal const val MAX_CONSECUTIVE_INVALID_TOOL_LOOPS = 3

    internal data class InvalidToolLoopInfo(
        val toolName: String,
        val consecutiveCount: Int,
        val errorSnippet: String
    )

    private fun isInvalidToolCallErrorText(text: String?): Boolean {
        if (text.isNullOrEmpty()) return false
        val low = text.lowercase(Locale.US)
        return low.contains("invalid arguments:") ||
            low.contains("error invalid tool call") ||
            low.contains("unknown tool:")
    }

    private fun canonicalizeJsonForSignature(node: Any?, depth: Int = 0): String {
        if (node == null || node === JSONObject.NULL) return "null"
        if (depth >= 8) return "..."
        return when (node) {
            is JSONObject -> {
                val keys = ArrayList<String>()
                val it = node.keys()
                while (it.hasNext()) {
                    keys.add(it.next())
                }
                keys.sort()
                val sb = StringBuilder("{")
                for (i in keys.indices) {
                    if (i > 0) sb.append(',')
                    val k = keys[i]
                    sb.append(JSONObject.quote(k)).append(':').append(canonicalizeJsonForSignature(node.opt(k), depth + 1))
                }
                sb.append('}')
                sb.toString()
            }
            is JSONArray -> {
                val sb = StringBuilder("[")
                for (i in 0 until node.length()) {
                    if (i > 0) sb.append(',')
                    sb.append(canonicalizeJsonForSignature(node.opt(i), depth + 1))
                }
                sb.append(']')
                sb.toString()
            }
            is String -> JSONObject.quote(node)
            else -> node.toString()
        }
    }

    /**
     * Detects when the trailing turns in a Gemini `contents` array consist of
     * [threshold] or more consecutive identical `functionCall` attempts that were
     * rejected with an invalid-arguments / unknown-tool error.
     */
    @JvmStatic
    @JvmOverloads
    internal fun detectRepeatedInvalidToolCallLoop(
        geminiReq: JSONObject?,
        threshold: Int = MAX_CONSECUTIVE_INVALID_TOOL_LOOPS
    ): InvalidToolLoopInfo? {
        if (geminiReq == null || threshold < 2) return null
        val contents = geminiReq.optJSONArray("contents") ?: return null
        if (contents.length() < threshold) return null

        var targetSig = ""
        var targetToolName = ""
        var targetErrorSnippet = ""
        var count = 0
        var awaitingCallForError = false
        var lastErrorSnippet = ""

        for (i in contents.length() - 1 downTo 0) {
            val turn = contents.optJSONObject(i) ?: continue
            val role = turn.optString("role", "user").trim().lowercase(Locale.US)
            val parts = turn.optJSONArray("parts") ?: continue

            var hasFuncResponse = false
            var responseIsInvalid = false
            var responseErrorText = ""
            var nonToolText = ""
            val callSigs = ArrayList<String>()
            val callNames = ArrayList<String>()

            for (j in 0 until parts.length()) {
                val p = parts.optJSONObject(j) ?: continue
                if (p.optBoolean("thought", false)) continue
                val fr = p.optJSONObject("functionResponse") ?: p.optJSONObject("function_response")
                if (fr != null) {
                    hasFuncResponse = true
                    val respText = fr.opt("response")?.toString().orEmpty()
                    if (isInvalidToolCallErrorText(respText)) {
                        responseIsInvalid = true
                        if (responseErrorText.isEmpty()) responseErrorText = respText
                    }
                    continue
                }
                val fc = p.optJSONObject("functionCall") ?: p.optJSONObject("function_call")
                if (fc != null) {
                    val name = optNonNullString(fc, "name").trim()
                    if (name.isEmpty()) continue
                    var rawArgs: Any? = fc.opt("args")
                    if (rawArgs is String) {
                        rawArgs = parseStrictToolArgs(rawArgs) ?: rawArgs
                    }
                    callNames.add(name)
                    callSigs.add(name + ":" + canonicalizeJsonForSignature(rawArgs))
                    continue
                }
                val txt = optNonNullString(p, "text")
                if (txt.isNotBlank()) {
                    nonToolText += if (nonToolText.isEmpty()) txt else "\n$txt"
                }
            }

            if (role == "model" || role == "assistant") {
                if (hasFuncResponse && !awaitingCallForError) {
                    if (!responseIsInvalid) break
                    awaitingCallForError = true
                    lastErrorSnippet = responseErrorText.trim().take(160)
                    if (callSigs.isEmpty()) continue
                }
                if (callSigs.isEmpty()) {
                    if (nonToolText.isNotEmpty()) break
                    continue
                }
                if (!awaitingCallForError) {
                    break
                }
                val turnSig = callSigs.joinToString("|")
                val turnTool = callNames.joinToString(", ")
                if (targetSig.isEmpty()) {
                    targetSig = turnSig
                    targetToolName = turnTool
                    targetErrorSnippet = lastErrorSnippet
                    count = 1
                } else if (turnSig == targetSig) {
                    count++
                } else {
                    break
                }
                awaitingCallForError = false
                if (count >= threshold) {
                    return InvalidToolLoopInfo(targetToolName, count, targetErrorSnippet)
                }
            } else {
                if (nonToolText.contains("<USER_REQUEST>", ignoreCase = true)) {
                    break
                }
                if (hasFuncResponse) {
                    if (!responseIsInvalid || awaitingCallForError) break
                    awaitingCallForError = true
                    lastErrorSnippet = responseErrorText.trim().take(160)
                } else if (isInvalidToolCallErrorText(nonToolText)) {
                    if (awaitingCallForError) break
                    awaitingCallForError = true
                    lastErrorSnippet = nonToolText.trim().take(160)
                } else if (nonToolText.isNotEmpty()) {
                    break
                }
            }
        }
        return null
    }
}

package com.paragrav.ai

import org.json.JSONArray
import org.json.JSONObject
import java.io.ByteArrayInputStream
import java.io.ByteArrayOutputStream
import java.io.InputStream
import java.io.SequenceInputStream
import java.nio.charset.StandardCharsets
import java.util.Locale
import java.util.zip.GZIPInputStream

/**
 * Rewrites upstream conversation title-generation prompts so generated titles are
 * concise (strictly <= 28 chars, 2-4 words), focus on the core topic, avoid echoing
 * the project/app name, match the user's language, and never truncate mid-word.
 *
 * Also provides output sanitization for non-stream JSON and SSE responses across
 * both direct GenAI and CloudCode `{"response": ...}` envelopes.
 */
object TitleGenOptimizer {

    const val MAX_TITLE_CHARS = 28
    const val TITLE_POLICY_MARKER = "[Paragrav Title Policy]"
    const val MAX_BUFFER_BYTES = 128 * 1024

    private const val TITLE_GEN_SYSTEM_MARKER_1 = "You are a conversation title generator."
    private const val TITLE_GEN_SYSTEM_MARKER_2 = "Respond with ONLY a short conversation title"
    private const val TITLE_GEN_CONTENTS_PREFIX =
        "You are a conversation title generator. The message provided is a transcript of a USER's request"

    private val TITLE_POLICY_REPLACEMENT =
        "Respond with ONLY a short, accurate conversation title describing the core topic or goal of the USER's request: " +
            "2-4 words, strictly $MAX_TITLE_CHARS characters or fewer (including spaces), title-cased, " +
            "no quotes, no trailing punctuation, and no prefix or explanation. " +
            "Focus on the specific subject, feature, or problem instead of generic verbs or filler words " +
            "(avoid \"Help\", \"Please\", \"Request\", \"Question\", \"Fix the\", \"Create a\", \"Tolong\", \"Bantu\", \"Buat\"). " +
            "Do not repeat the project, repository, or app name when obvious from context — prefer the concrete topic " +
            "(e.g. \"UI Redesign Concepts\" instead of \"Redesign My App UI Concepts\"). " +
            "Match the language of the USER's request while keeping technical terms, file names, abbreviations, and acronyms as-is. " +
            "Do not include markdown headers or syntax in your response."

    private val WEAK_TRAILING_WORDS = setOf(
        "and", "or", "for", "the", "a", "an", "of", "in", "on", "to", "with", "by",
        "at", "from", "dan", "atau", "untuk", "di", "ke", "dari", "yang", "dengan",
        "&", "-", "/", ":", "+", "vs"
    )

    private val LEADING_LABEL_PREFIXES = listOf(
        "conversation title:", "conversation title：",
        "title:", "title：",
        "judul:", "judul：",
        "topic:", "topic：",
        "topik:", "topik：",
        "summary:", "summary：",
        "ringkasan:", "ringkasan：",
        "subject:", "subject：",
        "subjek:", "subjek："
    )

    private val LEADING_FILLER_PREFIXES = listOf(
        listOf("please"),
        listOf("help", "me"),
        listOf("tolong"),
        listOf("bantu")
    )

    private fun codePointLen(s: String): Int = s.codePointCount(0, s.length)

    private fun collapseWhitespace(s: String): String =
        s.trim().split(Regex("\\s+")).filter { it.isNotEmpty() }.joinToString(" ")

    private fun stripTrailingTitlePunct(s: String): String {
        var end = s.length
        while (end > 0) {
            val cp = s.codePointBefore(end)
            val ch = cp.toChar()
            val shouldTrim = ch.isWhitespace() || ch in ".,:;!?-\u2013\u2014\u2026/&\"'\u201C\u201D\u2018\u2019`"
            if (!shouldTrim) break
            end -= Character.charCount(cp)
        }
        return s.substring(0, end).trim()
    }

    private fun extractPartsTextJoined(parts: JSONArray?): String {
        if (parts == null) return ""
        val sb = StringBuilder()
        for (i in 0 until parts.length()) {
            val part = parts.optJSONObject(i) ?: continue
            if (part.optBoolean("thought", false)) continue
            val txt = part.optString("text", "")
            if (txt.isNotEmpty()) sb.append(txt)
        }
        return sb.toString()
    }

    private fun extractSystemInstructionText(req: JSONObject?): String {
        if (req == null) return ""
        val sysInst = req.optJSONObject("systemInstruction") ?: req.optJSONObject("system_instruction") ?: return ""
        return extractPartsTextJoined(sysInst.optJSONArray("parts"))
    }

    fun isConversationTitleRequest(req: JSONObject?): Boolean {
        if (req == null) return false
        val sysText = extractSystemInstructionText(req)
        if (sysText.contains(TITLE_POLICY_MARKER)) return true
        if (sysText.contains(TITLE_GEN_SYSTEM_MARKER_1) && sysText.contains(TITLE_GEN_SYSTEM_MARKER_2)) {
            return true
        }
        val contents = req.optJSONArray("contents")
        if (contents != null && contents.length() == 1) {
            val turn = contents.optJSONObject(0) ?: return false
            val role = turn.optString("role", "").trim().lowercase(Locale.US)
            if (role.isNotEmpty() && role != "user") return false
            val text = extractPartsTextJoined(turn.optJSONArray("parts"))
            if (text.contains(TITLE_GEN_CONTENTS_PREFIX)) return true
        }
        return false
    }

    private fun rewriteTitleInstructionText(sys: String): String {
        if (sys.contains(TITLE_POLICY_MARKER)) return sys
        val trimmed = sys.trim()
        val idx = trimmed.indexOf(TITLE_GEN_SYSTEM_MARKER_2)
        val base = if (idx >= 0) trimmed.substring(0, idx).trim() else trimmed
        if (base.isEmpty()) {
            return "$TITLE_POLICY_MARKER $TITLE_POLICY_REPLACEMENT"
        }
        return "$base $TITLE_POLICY_MARKER $TITLE_POLICY_REPLACEMENT"
    }

    private fun rewriteSystemInstruction(sysInst: JSONObject): JSONObject {
        val out = JSONObject(sysInst.toString())
        val parts = out.optJSONArray("parts")
        if (parts == null || parts.length() == 0) {
            out.put("parts", JSONArray().put(JSONObject().put("text", "$TITLE_POLICY_MARKER $TITLE_POLICY_REPLACEMENT")))
            return out
        }
        val fullText = StringBuilder()
        var firstTextIdx = -1
        for (i in 0 until parts.length()) {
            val part = parts.optJSONObject(i) ?: continue
            if (part.has("text")) {
                if (firstTextIdx == -1) firstTextIdx = i
                fullText.append(part.optString("text", ""))
            }
        }
        val rewritten = rewriteTitleInstructionText(fullText.toString())
        if (firstTextIdx == -1) {
            val extra = JSONObject().put("text", rewritten)
            val newParts = JSONArray()
            for (i in 0 until parts.length()) newParts.put(parts.opt(i))
            newParts.put(extra)
            out.put("parts", newParts)
            return out
        }
        val newParts = JSONArray()
        for (i in 0 until parts.length()) {
            val part = parts.optJSONObject(i)
            if (part != null) {
                if (part.has("text")) {
                    if (i == firstTextIdx) {
                        val copy = JSONObject(part.toString())
                        copy.put("text", rewritten)
                        newParts.put(copy)
                    }
                    continue
                }
                newParts.put(JSONObject(part.toString()))
            } else {
                newParts.put(parts.opt(i))
            }
        }
        out.put("parts", newParts)
        return out
    }

    /**
     * Detects whether [req] is a conversation title-generation request and, if so,
     * rewrites the title policy prompt in-place and returns `true`. Returns `false`
     * without modifying [req] for all other requests.
     */
    fun rewriteInPlaceIfTitleRequest(req: JSONObject?): Boolean {
        if (!isConversationTitleRequest(req) || req == null) return false
        val sysInst = req.optJSONObject("systemInstruction")
        if (sysInst != null) {
            req.put("systemInstruction", rewriteSystemInstruction(sysInst))
            return true
        }
        val sysInstSnake = req.optJSONObject("system_instruction")
        if (sysInstSnake != null) {
            req.put("system_instruction", rewriteSystemInstruction(sysInstSnake))
            return true
        }
        val contents = req.optJSONArray("contents")
        if (contents != null && contents.length() > 0) {
            val turn = contents.optJSONObject(0)
            val parts = turn?.optJSONArray("parts")
            if (turn != null && parts != null) {
                for (i in 0 until parts.length()) {
                    val part = parts.optJSONObject(i) ?: continue
                    if (part.has("text")) {
                        part.put("text", rewriteTitleInstructionText(part.optString("text", "")))
                        break
                    }
                }
            }
        }
        return true
    }

    private fun stripLeadingLabelPrefix(s: String): String {
        var cur = s.trim()
        for (pass in 0 until 2) {
            val low = cur.lowercase(Locale.US)
            var matched = false
            for (pref in LEADING_LABEL_PREFIXES) {
                if (low.startsWith(pref)) {
                    cur = cur.substring(pref.length).trim()
                    matched = true
                    break
                }
            }
            if (!matched) break
        }
        return cur
    }

    private fun stripSymmetricUnderscoreToken(s: String): String {
        val words = s.trim().split(Regex("\\s+")).filter { it.isNotEmpty() }
        if (words.isEmpty()) return ""
        return words.map { w ->
            if (w.length >= 3 && w.startsWith("_") && w.endsWith("_")) {
                val inner = w.substring(1, w.length - 1)
                if (!inner.contains('_')) inner else w
            } else {
                w
            }
        }.joinToString(" ")
    }

    private fun stripMarkdownAndQuotes(input: String): String {
        var s = input.trim()
        for (pass in 0 until 4) {
            val prev = s
            s = s.trim().trimStart('#').trim()
            for (bullet in listOf("- ", "* ", "• ", "· ", "– ", "— ")) {
                if (s.startsWith(bullet)) {
                    s = s.substring(bullet.length).trim()
                    break
                }
            }
            s = stripLeadingLabelPrefix(s).trim()
            s = s.replace("**", "").replace("~~", "").replace("`", "").trim('*')
            s = stripSymmetricUnderscoreToken(s)
            s = s.trim().trim { it == '"' || it == '\'' || it == '\u201C' || it == '\u201D' || it == '\u2018' || it == '\u2019' || it == '`' }
            s = collapseWhitespace(s)
            if (s == prev) break
        }
        return s
    }

    private fun trimWeakEdges(input: String): String {
        val words = input.trim().split(Regex("\\s+")).filter { it.isNotEmpty() }.toMutableList()
        while (words.size > 1) {
            val last = words.last().trim { it in "\"'()[]{}.,:;!?" }.lowercase(Locale.US)
            if (last in WEAK_TRAILING_WORDS) {
                words.removeAt(words.size - 1)
            } else {
                break
            }
        }
        while (words.size > 1) {
            val first = words.first().trim { it in "\"'()[]{}.,:;!?" }.lowercase(Locale.US)
            if (first in WEAK_TRAILING_WORDS) {
                words.removeAt(0)
            } else {
                break
            }
        }
        return collapseWhitespace(words.joinToString(" "))
    }

    private fun stripRedundantWorkspaceHints(title: String, hints: List<String>): String {
        var cur = title
        for (rawHint in hints) {
            val hint = rawHint.trim()
            if (hint.length < 3) continue
            val words = cur.trim().split(Regex("\\s+")).filter { it.isNotEmpty() }
            if (words.size < 2) continue
            val lowHint = hint.lowercase(Locale.US)
            val kept = ArrayList<String>(words.size)
            var removed = false
            for (w in words) {
                val clean = w.trim { it in "\"'()[]{}.,:;!?-\u2013\u2014/\\" }.lowercase(Locale.US)
                if (clean == lowHint) {
                    removed = true
                } else {
                    kept.add(w)
                }
            }
            if (!removed || kept.isEmpty()) continue
            if (kept.size == 1 && codePointLen(stripTrailingTitlePunct(kept[0])) < 3) continue
            cur = collapseWhitespace(kept.joinToString(" "))
            cur = trimWeakEdges(cur)
        }
        return cur
    }

    private fun stripLeadingFillerPrefixes(title: String): String {
        var cur = title
        for (pass in 0 until 2) {
            val words = cur.trim().split(Regex("\\s+")).filter { it.isNotEmpty() }
            if (words.size < 2) break
            var matched = false
            for (prefWords in LEADING_FILLER_PREFIXES) {
                if (words.size - prefWords.size < 2) continue
                var ok = true
                for (i in prefWords.indices) {
                    val clean = words[i].trim { it in "\"'()[]{}.,:;!?" }.lowercase(Locale.US)
                    if (clean != prefWords[i]) {
                        ok = false
                        break
                    }
                }
                if (ok) {
                    cur = collapseWhitespace(words.drop(prefWords.size).joinToString(" "))
                    matched = true
                    break
                }
            }
            if (!matched) break
        }
        return cur
    }

    private fun clampTitleToMaxChars(s: String, maxChars: Int): String {
        if (codePointLen(s) <= maxChars) return stripTrailingTitlePunct(s)
        val words = s.trim().split(Regex("\\s+")).filter { it.isNotEmpty() }
        if (words.isEmpty()) return ""
        val kept = ArrayList<String>()
        var total = 0
        for (w in words) {
            val wLen = codePointLen(w)
            val add = if (kept.isEmpty()) wLen else wLen + 1
            if (total + add > maxChars) break
            kept.add(w)
            total += add
        }
        if (kept.isEmpty()) {
            val first = words[0]
            val endIdx = first.offsetByCodePoints(0, minOf(maxChars, codePointLen(first)))
            return stripTrailingTitlePunct(first.substring(0, endIdx))
        }
        var clamped = trimWeakEdges(kept.joinToString(" "))
        clamped = stripTrailingTitlePunct(clamped)
        if (clamped.isEmpty()) clamped = stripTrailingTitlePunct(kept[0])
        return clamped
    }

    @JvmOverloads
    fun sanitizeGeneratedTitle(
        raw: String?,
        maxChars: Int = MAX_TITLE_CHARS,
        vararg workspaceHints: String
    ): String {
        if (raw.isNullOrEmpty()) return ""
        val limit = if (maxChars > 0) maxChars else MAX_TITLE_CHARS
        val normalized = raw.replace("\r\n", "\n").replace("\r", "\n")
        var line = ""
        for (ln in normalized.split('\n')) {
            val trimmed = ln.trim()
            if (trimmed.isEmpty()) continue
            if (trimmed.lowercase(Locale.US).startsWith("```")) continue
            line = trimmed
            break
        }
        if (line.isEmpty()) return ""
        val fenceIdx = line.indexOf("```")
        if (fenceIdx > 0) line = line.substring(0, fenceIdx).trim()

        var cleaned = stripMarkdownAndQuotes(line)
        if (cleaned.isEmpty()) return ""
        cleaned = stripRedundantWorkspaceHints(cleaned, workspaceHints.toList())
        cleaned = stripLeadingFillerPrefixes(cleaned)
        cleaned = collapseWhitespace(cleaned)
        cleaned = stripTrailingTitlePunct(cleaned)
        if (cleaned.isEmpty()) {
            return clampTitleToMaxChars(collapseWhitespace(line), limit)
        }
        return clampTitleToMaxChars(cleaned, limit)
    }

    private fun sanitizeGeminiParts(
        parts: JSONArray,
        maxChars: Int,
        workspaceHints: List<String>
    ): Pair<JSONArray, Boolean> {
        val textBuf = StringBuilder()
        var hasNonThoughtText = false
        var hasNonTextNonThought = false
        var firstThoughtSigKey: String? = null
        var firstThoughtSig: Any? = null

        for (i in 0 until parts.length()) {
            val part = parts.optJSONObject(i)
            if (part == null) {
                hasNonTextNonThought = true
                continue
            }
            if (part.optBoolean("thought", false)) continue
            if (part.has("text")) {
                hasNonThoughtText = true
                textBuf.append(part.optString("text", ""))
                if (firstThoughtSigKey == null && part.has("thoughtSignature")) {
                    firstThoughtSigKey = "thoughtSignature"
                    firstThoughtSig = part.opt("thoughtSignature")
                }
            } else {
                hasNonTextNonThought = true
            }
        }
        if (!hasNonThoughtText || hasNonTextNonThought) {
            return Pair(parts, false)
        }
        val sanitized = sanitizeGeneratedTitle(textBuf.toString(), maxChars, *workspaceHints.toTypedArray())
        if (sanitized.isEmpty()) return Pair(parts, false)

        val outParts = JSONArray()
        var inserted = false
        for (i in 0 until parts.length()) {
            val part = parts.optJSONObject(i)
            if (part == null) {
                outParts.put(parts.opt(i))
                continue
            }
            if (part.optBoolean("thought", false)) {
                outParts.put(part)
                continue
            }
            if (part.has("text")) {
                if (!inserted) {
                    val newPart = JSONObject().put("text", sanitized)
                    if (firstThoughtSigKey != null) {
                        newPart.put(firstThoughtSigKey, firstThoughtSig)
                    }
                    outParts.put(newPart)
                    inserted = true
                }
                continue
            }
            outParts.put(part)
        }
        if (!inserted) {
            outParts.put(JSONObject().put("text", sanitized))
        }
        return Pair(outParts, true)
    }

    @JvmOverloads
    fun sanitizeGeminiResponseJson(
        body: ByteArray?,
        maxChars: Int = MAX_TITLE_CHARS,
        vararg workspaceHints: String
    ): ByteArray? {
        if (body == null || body.isEmpty()) return null
        val raw = String(body, StandardCharsets.UTF_8).trim()
        if (raw.isEmpty()) return null
        val parsed = try {
            JSONObject(raw)
        } catch (_: Exception) {
            return null
        }
        val target = parsed.optJSONObject("response") ?: parsed
        val candidates = target.optJSONArray("candidates") ?: return null
        if (candidates.length() == 0) return null
        val cand = candidates.optJSONObject(0) ?: return null
        val content = cand.optJSONObject("content") ?: return null
        val parts = content.optJSONArray("parts") ?: return null
        if (parts.length() == 0) return null
        val (newParts, changed) = sanitizeGeminiParts(parts, maxChars, workspaceHints.toList())
        if (!changed) return null
        content.put("parts", newParts)
        return parsed.toString().toByteArray(StandardCharsets.UTF_8)
    }

    @JvmOverloads
    fun sanitizeGeminiSseBody(
        body: ByteArray?,
        maxChars: Int = MAX_TITLE_CHARS,
        vararg workspaceHints: String
    ): ByteArray? {
        if (body == null || body.isEmpty()) return null
        val limit = if (maxChars > 0) maxChars else MAX_TITLE_CHARS
        val normalized = String(body, StandardCharsets.UTF_8)
            .replace("\r\n", "\n")
            .replace("\r", "\n")
        val blocks = normalized.split("\n\n")

        val accumulatedText = StringBuilder()
        val preservedThoughtEvents = ArrayList<String>()
        var lastThoughtParts: JSONArray? = null
        var finishReason = ""
        var usageMetadata: Any? = null
        var modelVersion = ""
        var responseId = ""
        var createTime = ""
        var promptFeedback: Any? = null
        var safetyRatings: Any? = null
        var groundingMetadata: Any? = null
        var usedCloudCodeEnvelope = false
        var sawAnyEnvelope = false
        var sawDone = false
        var badPayload = false
        var hasNonTextPart = false

        for (rawBlock in blocks) {
            val blk = rawBlock.trim()
            if (blk.isEmpty()) continue
            val dataLines = ArrayList<String>()
            val otherLines = ArrayList<String>()
            for (ln in blk.split('\n')) {
                val t = ln.trim()
                if (t.startsWith("data:")) {
                    dataLines.add(t.substringAfter("data:").trim())
                } else if (t.isNotEmpty() && !t.startsWith(":")) {
                    otherLines.add(t)
                }
            }
            if (dataLines.isEmpty()) continue
            val payload = dataLines.joinToString("\n").trim()
            if (payload.isEmpty()) continue
            if (payload == "[DONE]") {
                sawDone = true
                continue
            }
            val parsed = try {
                JSONObject(payload)
            } catch (_: Exception) {
                badPayload = true
                break
            }
            val responseObj = parsed.optJSONObject("response")
            val target = responseObj ?: parsed
            if (responseObj != null) usedCloudCodeEnvelope = true
            sawAnyEnvelope = true

            target.optString("modelVersion", "").takeIf { it.isNotEmpty() }?.let { modelVersion = it }
            target.optString("responseId", "").takeIf { it.isNotEmpty() }?.let { responseId = it }
            target.optString("createTime", "").takeIf { it.isNotEmpty() }?.let { createTime = it }
            target.opt("promptFeedback")?.let { promptFeedback = it }
            (target.opt("usageMetadata") ?: target.opt("usage_metadata"))?.let { usageMetadata = it }

            val candidates = target.optJSONArray("candidates") ?: continue
            if (candidates.length() == 0) continue
            val cand = candidates.optJSONObject(0) ?: continue
            cand.optString("finishReason", "").takeIf { it.isNotEmpty() }?.let { finishReason = it }
            cand.optString("finish_reason", "").takeIf { it.isNotEmpty() }?.let { finishReason = it }
            cand.opt("safetyRatings")?.let { safetyRatings = it }
            cand.opt("groundingMetadata")?.let { groundingMetadata = it }
            val content = cand.optJSONObject("content") ?: continue
            val parts = content.optJSONArray("parts") ?: continue

            var hasThoughtPart = false
            for (i in 0 until parts.length()) {
                val part = parts.optJSONObject(i) ?: continue
                if (part.optBoolean("thought", false)) {
                    hasThoughtPart = true
                    continue
                }
                if (part.has("text")) {
                    accumulatedText.append(part.optString("text", ""))
                } else {
                    hasNonTextPart = true
                }
            }
            if (hasThoughtPart) {
                lastThoughtParts = parts
                preservedThoughtEvents.add("data: $payload\n\n")
            }
            if (otherLines.isNotEmpty()) {
                badPayload = true
                break
            }
        }

        if (badPayload || !sawAnyEnvelope || hasNonTextPart || accumulatedText.isEmpty()) {
            return null
        }
        val sanitized = sanitizeGeneratedTitle(accumulatedText.toString(), limit, *workspaceHints)
        if (sanitized.isEmpty()) return null

        val finalParts = JSONArray()
        if (lastThoughtParts != null) {
            val thoughtParts = lastThoughtParts
            for (i in 0 until thoughtParts.length()) {
                val part = thoughtParts.optJSONObject(i) ?: continue
                if (part.optBoolean("thought", false)) {
                    finalParts.put(part)
                }
            }
        }
        finalParts.put(JSONObject().put("text", sanitized))

        val finalFinishReason = finishReason.ifEmpty { "STOP" }
        val candObj = JSONObject()
            .put("content", JSONObject().put("role", "model").put("parts", finalParts))
            .put("finishReason", finalFinishReason)
        if (safetyRatings != null) candObj.put("safetyRatings", safetyRatings)
        if (groundingMetadata != null) candObj.put("groundingMetadata", groundingMetadata)

        val innerObj = JSONObject().put("candidates", JSONArray().put(candObj))
        if (modelVersion.isNotEmpty()) innerObj.put("modelVersion", modelVersion)
        if (responseId.isNotEmpty()) innerObj.put("responseId", responseId)
        if (createTime.isNotEmpty()) innerObj.put("createTime", createTime)
        if (promptFeedback != null) innerObj.put("promptFeedback", promptFeedback)
        if (usageMetadata != null) innerObj.put("usageMetadata", usageMetadata)

        val finalPayload: JSONObject = if (usedCloudCodeEnvelope) {
            JSONObject().put("response", innerObj)
        } else {
            innerObj
        }

        val out = StringBuilder()
        for (ev in preservedThoughtEvents) out.append(ev)
        out.append("data: ").append(finalPayload.toString()).append("\n\n")
        if (sawDone) out.append("data: [DONE]\n\n")
        return out.toString().toByteArray(StandardCharsets.UTF_8)
    }

    /**
     * Combines an already-read [prefix] with the remainder of [rest] into a single [InputStream].
     */
    fun sequenceStream(prefix: ByteArray, rest: InputStream): InputStream =
        SequenceInputStream(ByteArrayInputStream(prefix), rest)

    /**
     * Reads up to [maxBytes] from [input]. Returns `(prefix, eof)`.
     * When `eof == true`, [prefix] is the entire stream content and did not exceed
     * [maxBytes]. When `eof == false`, [prefix] holds the bytes read so far and the
     * caller can reconstruct the full stream with [sequenceStream].
     */
    fun readBoundedPrefix(input: java.io.InputStream, maxBytes: Int = MAX_BUFFER_BYTES): Pair<ByteArray, Boolean> {
        val out = ByteArrayOutputStream()
        val buf = ByteArray(8192)
        var total = 0
        while (true) {
            val n = input.read(buf)
            if (n == -1) return Pair(out.toByteArray(), true)
            if (n == 0) continue
            if (total + n > maxBytes) {
                out.write(buf, 0, n)
                return Pair(out.toByteArray(), false)
            }
            out.write(buf, 0, n)
            total += n
        }
    }

    /**
     * Buffers an InputStream up to [MAX_BUFFER_BYTES]. Returns `null` if the stream
     * exceeds the cap so the caller can fall back to raw streaming without truncation.
     */
    fun readBoundedBytes(input: java.io.InputStream?, maxBytes: Int = MAX_BUFFER_BYTES): ByteArray? {
        if (input == null) return ByteArray(0)
        val (prefix, eof) = readBoundedPrefix(input, maxBytes)
        return if (eof) prefix else null
    }

    fun maybeGunzipBounded(raw: ByteArray?, contentEncoding: String?, maxBytes: Int = MAX_BUFFER_BYTES): ByteArray? {
        if (raw == null) return null
        if (contentEncoding.isNullOrBlank() || !contentEncoding.lowercase(Locale.US).contains("gzip")) {
            return raw
        }
        return try {
            GZIPInputStream(ByteArrayInputStream(raw)).use { gzis ->
                readBoundedBytes(gzis, maxBytes)
            }
        } catch (_: Exception) {
            null
        }
    }

    fun sanitizeResponseBytes(
        responseBytes: ByteArray,
        contentEncoding: String?,
        isStream: Boolean,
        maxChars: Int = MAX_TITLE_CHARS,
        vararg workspaceHints: String
    ): ByteArray? {
        val plain = maybeGunzipBounded(responseBytes, contentEncoding) ?: return null
        return if (isStream) {
            sanitizeGeminiSseBody(plain, maxChars, *workspaceHints)
        } else {
            sanitizeGeminiResponseJson(plain, maxChars, *workspaceHints)
        }
    }

    /**
     * Decodes raw HTTP/1.1 chunked SSE bytes produced by `GeminiWireTranslator` stream
     * helpers (`writeSseHeaders` + `writeHttpChunk`), strips framing, and sanitizes the
     * inner Gemini/CloudCode SSE stream. Returns `null` on parse/decode/sanitize failure
     * so the caller can replay the original raw bytes verbatim.
     */
    @JvmOverloads
    fun decodeHttpChunkedSseAndSanitize(
        rawHttpBytes: ByteArray,
        maxChars: Int = MAX_TITLE_CHARS,
        vararg workspaceHints: String
    ): ByteArray? {
        if (rawHttpBytes.isEmpty()) return null
        val sepIdx = indexOfBytes(rawHttpBytes, byteArrayOf('\r'.code.toByte(), '\n'.code.toByte(), '\r'.code.toByte(), '\n'.code.toByte()))
        if (sepIdx < 0) return null
        val headerText = String(rawHttpBytes, 0, sepIdx, StandardCharsets.ISO_8859_1)
        var isChunked = false
        for (line in headerText.split("\r\n")) {
            val colon = line.indexOf(':')
            if (colon <= 0) continue
            val name = line.substring(0, colon).trim().lowercase(Locale.US)
            val value = line.substring(colon + 1).trim().lowercase(Locale.US)
            if (name == "transfer-encoding" && value.contains("chunked")) {
                isChunked = true
            }
        }
        val bodyStart = sepIdx + 4
        val bodyBytes = if (isChunked) {
            decodeChunkedBody(rawHttpBytes, bodyStart) ?: return null
        } else {
            rawHttpBytes.copyOfRange(bodyStart, rawHttpBytes.size)
        }
        return sanitizeGeminiSseBody(bodyBytes, maxChars, *workspaceHints)
    }

    private fun indexOfBytes(haystack: ByteArray, needle: ByteArray): Int {
        if (needle.isEmpty() || haystack.size < needle.size) return -1
        val last = haystack.size - needle.size
        outer@ for (i in 0..last) {
            for (j in needle.indices) {
                if (haystack[i + j] != needle[j]) continue@outer
            }
            return i
        }
        return -1
    }

    private fun decodeChunkedBody(raw: ByteArray, startOffset: Int): ByteArray? {
        val out = ByteArrayOutputStream()
        var pos = startOffset
        while (pos < raw.size) {
            var lineEnd = pos
            while (lineEnd + 1 < raw.size && !(raw[lineEnd] == '\r'.code.toByte() && raw[lineEnd + 1] == '\n'.code.toByte())) {
                lineEnd++
            }
            if (lineEnd + 1 >= raw.size) return null
            val line = String(raw, pos, lineEnd - pos, StandardCharsets.US_ASCII).trim()
            val semi = line.indexOf(';')
            val hexPart = (if (semi >= 0) line.substring(0, semi) else line).trim()
            val chunkLen = hexPart.toIntOrNull(16) ?: return null
            pos = lineEnd + 2
            if (chunkLen == 0) break
            if (pos + chunkLen > raw.size) return null
            out.write(raw, pos, chunkLen)
            pos += chunkLen
            if (pos + 2 <= raw.size && raw[pos] == '\r'.code.toByte() && raw[pos + 1] == '\n'.code.toByte()) {
                pos += 2
            } else if (pos < raw.size && raw[pos] == '\n'.code.toByte()) {
                pos += 1
            } else {
                return null
            }
        }
        return out.toByteArray()
    }

    /**
     * Rewrites a raw HTTP/1.1 response (headers + optional chunked framing) carrying a
     * title-generation JSON/SSE payload into a sanitized uncompressed HTTP response.
     * Returns `null` if the payload could not be decoded or changed.
     */
    @JvmOverloads
    fun decodeRawHttpResponseAndSanitize(
        rawHttpBytes: ByteArray,
        isStream: Boolean,
        maxChars: Int = MAX_TITLE_CHARS,
        vararg workspaceHints: String
    ): ByteArray? {
        val sepIdx = indexOfBytes(rawHttpBytes, byteArrayOf('\r'.code.toByte(), '\n'.code.toByte(), '\r'.code.toByte(), '\n'.code.toByte()))
        if (sepIdx < 0) return null
        val headerText = String(rawHttpBytes, 0, sepIdx, StandardCharsets.ISO_8859_1)
        val lines = headerText.split("\r\n")
        if (lines.isEmpty() || !lines[0].startsWith("HTTP/")) return null
        val statusCode = lines[0].split(" ").getOrNull(1)?.toIntOrNull() ?: return null
        if (statusCode !in 200..299) return null
        var isChunked = false
        var contentType = "application/json; charset=utf-8"
        var contentEncoding: String? = null
        for (i in 1 until lines.size) {
            val line = lines[i]
            val colon = line.indexOf(':')
            if (colon <= 0) continue
            val name = line.substring(0, colon).trim().lowercase(Locale.US)
            val value = line.substring(colon + 1).trim()
            when (name) {
                "transfer-encoding" -> if (value.lowercase(Locale.US).contains("chunked")) isChunked = true
                "content-type" -> if (value.isNotEmpty()) contentType = value
                "content-encoding" -> if (value.isNotEmpty()) contentEncoding = value
            }
        }
        val bodyStart = sepIdx + 4
        val bodyBytes = if (isChunked) {
            decodeChunkedBody(rawHttpBytes, bodyStart) ?: return null
        } else {
            rawHttpBytes.copyOfRange(bodyStart, rawHttpBytes.size)
        }
        val plain = maybeGunzipBounded(bodyBytes, contentEncoding) ?: bodyBytes
        val wasGzip = contentEncoding?.lowercase(Locale.US)?.contains("gzip") == true
        val sseEffective = isStream || contentType.lowercase(Locale.US).contains("text/event-stream")
        val sanitized = if (sseEffective) {
            sanitizeGeminiSseBody(plain, maxChars, *workspaceHints)
        } else {
            sanitizeGeminiResponseJson(plain, maxChars, *workspaceHints)
        } ?: return null
        val outSb = StringBuilder()
        outSb.append(lines[0]).append("\r\n")
        outSb.append("Content-Type: ").append(if (sseEffective) "text/event-stream; charset=utf-8" else contentType).append("\r\n")
        outSb.append("Content-Length: ").append(sanitized.size).append("\r\n")
        if (sseEffective) outSb.append("Cache-Control: no-cache\r\n")
        outSb.append("Connection: close\r\n\r\n")
        val headerBytes = outSb.toString().toByteArray(StandardCharsets.ISO_8859_1)
        if (wasGzip) {
            // already decoded; headers omit Content-Encoding
        }
        val out = ByteArray(headerBytes.size + sanitized.size)
        System.arraycopy(headerBytes, 0, out, 0, headerBytes.size)
        System.arraycopy(sanitized, 0, out, headerBytes.size, sanitized.size)
        return out
    }

    /**
     * Wraps an OutputStream for already-converted Gemini/CloudCode JSON or SSE chunks
     * produced by GeminiWireTranslator (when `isStream=false` or `isStream=true`).
     */
    fun sanitizeTranslatedBufferedBody(
        rawBytes: ByteArray,
        isStream: Boolean,
        maxChars: Int = MAX_TITLE_CHARS,
        vararg workspaceHints: String
    ): ByteArray? {
        return if (isStream) {
            sanitizeGeminiSseBody(rawBytes, maxChars, *workspaceHints)
        } else {
            sanitizeGeminiResponseJson(rawBytes, maxChars, *workspaceHints)
        }
    }
}

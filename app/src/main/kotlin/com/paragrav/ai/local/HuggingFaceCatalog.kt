package com.paragrav.ai.local

import org.json.JSONArray
import org.json.JSONException
import org.json.JSONObject
import java.io.ByteArrayOutputStream
import java.io.IOException
import java.io.InputStream
import java.net.HttpURLConnection
import java.net.InetAddress
import java.net.URI
import java.net.URL
import java.net.URLEncoder
import java.nio.charset.StandardCharsets
import java.util.ArrayList
import java.util.Collections
import java.util.LinkedHashMap
import java.util.Locale
import java.util.regex.Pattern

/**
 * Curated Android ARM64 GGUF & LiteRT-LM (NPU) catalog, strict Hugging Face URL/filename
 * validation, device compatibility estimation, and live multi-format HF Hub API queries.
 */
object HuggingFaceCatalog {

    private const val HUB_CONNECT_TIMEOUT_MS = 10_000
    private const val HUB_READ_TIMEOUT_MS = 15_000
    private const val MAX_HUB_RESPONSE_BYTES = 2 * 1024 * 1024
    private const val MAX_REDIRECTS = 5
    private const val MB = 1024L * 1024L

    internal fun interface RedirectValidator {
        fun isAllowed(url: String): Boolean
    }

    private val REPO_ID_PATTERN: Pattern =
        Pattern.compile("^[A-Za-z0-9][A-Za-z0-9._-]{0,95}/[A-Za-z0-9][A-Za-z0-9._-]{0,95}$")
    private val GGUF_FILENAME_PATTERN: Pattern =
        Pattern.compile("^[A-Za-z0-9][A-Za-z0-9._-]{0,180}\\.gguf$", Pattern.CASE_INSENSITIVE)
    private val QUANT_PATTERN: Pattern =
        Pattern.compile(
            "(?i)(?:^|[-_.])(IQ[1-4]_[A-Z0-9]+|Q[2-8]_[A-Z0-9_]+|Q[48]|DYNAMIC_INT[48]|DYN_INT[48]|INT[48]|WI[48]B\\d+|F16|F32|FP16|FP32|BF16|MXFP4|DYNAMIC)(?:$|[-_.])"
        )
    private val IPV4_PATTERN: Pattern =
        Pattern.compile("^\\d{1,3}\\.\\d{1,3}\\.\\d{1,3}\\.\\d{1,3}$")

    private val ALLOWED_HOST_EXACT = arrayOf(
        "huggingface.co",
        "www.huggingface.co",
        "hf.co",
        "cdn-lfs.huggingface.co",
        "cdn-lfs.hf.co",
        "cas-bridge.xethub.hf.co",
        "xethub.hf.co"
    )

    private val ALLOWED_HOST_SUFFIX = arrayOf(
        ".huggingface.co",
        ".hf.co",
        ".xethub.hf.co",
        ".cloudfront.net",
        ".amazonaws.com"
    )

    class CatalogEntry @JvmOverloads constructor(
        @JvmField val repoId: String,
        @JvmField val filename: String,
        @JvmField val displayName: String,
        @JvmField val description: String,
        @JvmField val sizeMb: Long,
        @JvmField val minRamMb: Long,
        @JvmField val thinking: Boolean,
        @JvmField val vision: Boolean,
        @JvmField val recommended: Boolean,
        @JvmField val quantization: String,
        @JvmField val format: LocalModelFormat = LocalModelFormat.fromFilename(filename) ?: LocalModelFormat.GGUF
    ) {
        fun toJson(totalRamMb: Long, availRamMb: Long, freeStorageMb: Long): JSONObject {
            val obj = JSONObject()
            try {
                val fileBytes = sizeMb * MB
                val targetHint = LocalModelFormat.parseArtifactTargetHint(filename, format)
                obj.put("id", repoId)
                obj.put("repoId", repoId)
                obj.put("filename", filename)
                obj.put("displayName", displayName)
                obj.put("description", description)
                obj.put("sizeMb", sizeMb)
                obj.put("sizeBytes", fileBytes)
                obj.put("minRamMb", minRamMb)
                obj.put("thinking", thinking)
                obj.put("vision", vision)
                obj.put("format", format.id)
                obj.put("engine", format.engine)
                obj.put("npuReady", format.isLiteRt)
                obj.put("targetLabel", targetHint.targetLabel)
                obj.put("targetVendor", targetHint.targetVendor)
                obj.put("acceleratorHint", targetHint.acceleratorHint)
                obj.put("androidCompatible", targetHint.androidCompatible)
                val compat = computeCompatibility(fileBytes, totalRamMb, availRamMb, freeStorageMb)
                val safeRecommended = recommended && "compatible" == compat.optString("level", "")
                obj.put("recommended", safeRecommended)
                obj.put("quantization", quantization)
                obj.put("curated", true)
                obj.put("compatibility", compat)
            } catch (_: Exception) {
            }
            return obj
        }
    }

    private val CURATED_CATALOG: List<CatalogEntry> = Collections.unmodifiableList(
        listOf(
            // Curated LiteRT-LM NPU-ready models (official Google AI Edge litert-community, ungated)
            CatalogEntry(
                "litert-community/gemma-4-E2B-it-litert-lm",
                "gemma-4-E2B-it.litertlm",
                "Gemma 4 E2B (LiteRT NPU)",
                "Google AI Edge LiteRT-LM model with NPU, GPU, and CPU support (inspect repo for SoC-specific NPU builds).",
                2366L, 6144L, true, false, true, "INT4", LocalModelFormat.LITERTLM
            ),
            CatalogEntry(
                "litert-community/Qwen3-0.6B",
                "Qwen3-0.6B.litertlm",
                "Qwen3 0.6B (LiteRT NPU)",
                "Ultra-fast compact LiteRT-LM reasoning model for NPU, GPU, and CPU on any 4 GB+ phone.",
                585L, 3072L, true, false, true, "INT8", LocalModelFormat.LITERTLM
            ),
            CatalogEntry(
                "litert-community/Qwen2.5-1.5B-Instruct",
                "Qwen2.5-1.5B-Instruct_multi-prefill-seq_q8_ekv4096.litertlm",
                "Qwen2.5 1.5B (LiteRT NPU)",
                "Fast LiteRT-LM chat & coding assistant with 4K KV cache for NPU/GPU/CPU.",
                1523L, 4096L, false, false, false, "Q8", LocalModelFormat.LITERTLM
            ),
            CatalogEntry(
                "litert-community/DeepSeek-R1-Distill-Qwen-1.5B",
                "DeepSeek-R1-Distill-Qwen-1.5B_multi-prefill-seq_q8_ekv4096.litertlm",
                "DeepSeek R1 Qwen 1.5B (LiteRT)",
                "Distilled chain-of-thought reasoning model packaged for LiteRT-LM NPU/GPU/CPU.",
                1748L, 6144L, true, false, false, "Q8", LocalModelFormat.LITERTLM
            ),
            CatalogEntry(
                "litert-community/gemma-4-E4B-it-litert-lm",
                "gemma-4-E4B-it.litertlm",
                "Gemma 4 E4B (LiteRT NPU)",
                "Higher-capability Gemma 4 LiteRT-LM model for 8 GB+ devices with NPU/GPU/CPU.",
                3324L, 8192L, true, false, false, "INT4", LocalModelFormat.LITERTLM
            ),
            // Curated GGUF models (llama.cpp)
            CatalogEntry(
                "unsloth/Qwen3-1.7B-GGUF",
                "Qwen3-1.7B-Q4_K_M.gguf",
                "Qwen3 1.7B",
                "Fast lightweight reasoning model ideal for 4 GB+ phones.",
                1110L, 4096L, true, false, false, "Q4_K_M", LocalModelFormat.GGUF
            ),
            CatalogEntry(
                "unsloth/Qwen3-4B-GGUF",
                "Qwen3-4B-Q4_K_M.gguf",
                "Qwen3 4B",
                "Best overall balance of reasoning, coding, and memory usage.",
                2500L, 6144L, true, false, true, "Q4_K_M", LocalModelFormat.GGUF
            ),
            CatalogEntry(
                "bartowski/Qwen2.5-Coder-3B-Instruct-GGUF",
                "Qwen2.5-Coder-3B-Instruct-Q4_K_M.gguf",
                "Qwen2.5 Coder 3B",
                "Compact coding specialist tuned for tool calls and edits.",
                1930L, 6144L, false, false, false, "Q4_K_M", LocalModelFormat.GGUF
            ),
            CatalogEntry(
                "unsloth/gemma-3-4b-it-GGUF",
                "gemma-3-4b-it-Q4_K_M.gguf",
                "Gemma 3 4B Instruct",
                "Strong general assistant with clean instruction following.",
                2490L, 8192L, false, false, false, "Q4_K_M", LocalModelFormat.GGUF
            ),
            CatalogEntry(
                "bartowski/Llama-3.2-3B-Instruct-GGUF",
                "Llama-3.2-3B-Instruct-Q4_K_M.gguf",
                "Llama 3.2 3B Instruct",
                "Responsive everyday chat and summarization model.",
                2020L, 6144L, false, false, false, "Q4_K_M", LocalModelFormat.GGUF
            ),
            CatalogEntry(
                "bartowski/Qwen2.5-Coder-7B-Instruct-GGUF",
                "Qwen2.5-Coder-7B-Instruct-Q4_K_M.gguf",
                "Qwen2.5 Coder 7B",
                "High-quality code generation for 12 GB+ devices.",
                4680L, 12288L, false, false, false, "Q4_K_M", LocalModelFormat.GGUF
            ),
            CatalogEntry(
                "unsloth/Qwen3-8B-GGUF",
                "Qwen3-8B-Q4_K_M.gguf",
                "Qwen3 8B",
                "Top local reasoning quality for flagship 12 GB+ phones.",
                5030L, 12288L, true, false, false, "Q4_K_M", LocalModelFormat.GGUF
            )
        )
    )

    @JvmStatic
    fun getCuratedCatalog(): List<CatalogEntry> = CURATED_CATALOG

    @JvmStatic
    fun getCuratedCatalogJson(totalRamMb: Long, availRamMb: Long, freeStorageMb: Long): JSONArray {
        val arr = JSONArray()
        for (entry in CURATED_CATALOG) {
            arr.put(entry.toJson(totalRamMb, availRamMb, freeStorageMb))
        }
        return arr
    }

    @JvmStatic
    fun findCuratedByRepo(repoId: String?): CatalogEntry? {
        if (repoId == null) {
            return null
        }
        val norm = repoId.trim()
        for (entry in CURATED_CATALOG) {
            if (entry.repoId.equals(norm, ignoreCase = true)) {
                return entry
            }
        }
        return null
    }

    @JvmStatic
    fun validateRepoId(repoId: String?): Boolean {
        if (repoId == null) {
            return false
        }
        val s = repoId.trim()
        if (s.isEmpty() || s.contains("..") || s.contains("\\") || s.contains("//")) {
            return false
        }
        return REPO_ID_PATTERN.matcher(s).matches()
    }

    /**
     * Strictly validates a single-segment `.gguf` filename (no path separators).
     */
    @JvmStatic
    fun validateGgufFilename(filename: String?): Boolean {
        if (filename == null) {
            return false
        }
        val s = filename.trim()
        if (s.isEmpty() || s.contains("..") || s.contains("/") || s.contains("\\") || s.indexOf('\u0000') >= 0) {
            return false
        }
        return GGUF_FILENAME_PATTERN.matcher(s).matches()
    }

    /**
     * Validates a Hugging Face model artifact filename/path in `.gguf`, `.litertlm`, or `.litert` format.
     */
    @JvmStatic
    fun validateModelFilename(filename: String?): Boolean {
        return LocalModelFormat.isValidHfModelPath(filename)
    }

    @JvmStatic
    fun validateLiteRtFilename(filename: String?): Boolean {
        return LocalModelFormat.isValidLiteRtFilename(filename)
    }

    @JvmStatic
    fun buildDownloadUrl(repoId: String?, filename: String?): String {
        if (!validateRepoId(repoId)) {
            throw IllegalArgumentException("Invalid Hugging Face repo ID: $repoId")
        }
        if (!validateModelFilename(filename)) {
            throw IllegalArgumentException("Invalid local model filename: $filename")
        }
        val cleanPath = filename!!.trim()
        return "https://huggingface.co/${repoId!!.trim()}/resolve/main/$cleanPath?download=true"
    }

    /**
     * Strictly allows only HTTPS Hugging Face / CDN URLs and rejects HTTP, userinfo,
     * loopback hostnames, literal private/loopback IPs, and non-standard schemes.
     */
    @JvmStatic
    fun isAllowedDownloadRedirectUrl(rawUrl: String?): Boolean {
        if (rawUrl == null) {
            return false
        }
        val trimmed = rawUrl.trim()
        if (trimmed.isEmpty() || trimmed.length > 4096) {
            return false
        }
        for (i in 0 until trimmed.length) {
            val c = trimmed[i]
            if (c.code <= 0x1F || c.code == 0x7F || c == '\\') {
                return false
            }
        }
        val uri: URI = try {
            URI.create(trimmed)
        } catch (_: IllegalArgumentException) {
            return false
        }
        val scheme = uri.scheme
        if (scheme == null || !"https".equals(scheme, ignoreCase = true)) {
            return false
        }
        if (!uri.rawUserInfo.isNullOrEmpty()) {
            return false
        }
        val port = uri.port
        if (port != -1 && port != 443) {
            return false
        }
        val host = uri.host
        if (host.isNullOrBlank()) {
            return false
        }
        var h = host.trim().lowercase(Locale.US)
        if (h.endsWith(".")) {
            h = h.substring(0, h.length - 1)
        }
        if (h.isEmpty() ||
            "localhost" == h ||
            h.endsWith(".localhost") ||
            h.endsWith(".local") ||
            h.endsWith(".internal") ||
            h.contains(":") ||
            h.startsWith("[")
        ) {
            return false
        }
        if (IPV4_PATTERN.matcher(h).matches()) {
            return false
        }
        try {
            if (isDisallowedIpLiteral(h)) {
                return false
            }
        } catch (_: Exception) {
            return false
        }
        return isAllowlistedHost(h)
    }

    private fun isAllowlistedHost(lowerHost: String): Boolean {
        for (exact in ALLOWED_HOST_EXACT) {
            if (lowerHost == exact) {
                return true
            }
        }
        for (suffix in ALLOWED_HOST_SUFFIX) {
            if (lowerHost.endsWith(suffix) && lowerHost.length > suffix.length) {
                return true
            }
        }
        return false
    }

    private fun isDisallowedIpLiteral(host: String): Boolean {
        var allNumericOrDot = true
        for (i in 0 until host.length) {
            val c = host[i]
            if (!(c in '0'..'9' || c == '.')) {
                allNumericOrDot = false
                break
            }
        }
        if (!allNumericOrDot) {
            return false
        }
        return try {
            val addr = InetAddress.getByName(host)
            addr.isAnyLocalAddress ||
                addr.isLoopbackAddress ||
                addr.isLinkLocalAddress ||
                addr.isSiteLocalAddress ||
                addr.isMulticastAddress
        } catch (_: Exception) {
            true
        }
    }

    @JvmStatic
    fun extractQuantizationTag(filename: String?): String {
        if (filename.isNullOrBlank()) {
            return "UNKNOWN"
        }
        val base = LocalModelFormat.stripExtension(filename.substringAfterLast('/').trim())
        val m = QUANT_PATTERN.matcher(base)
        var found: String? = null
        while (m.find()) {
            found = m.group(1)
        }
        if (found != null) {
            val upper = found.uppercase(Locale.US)
            return when (upper) {
                "DYNAMIC_INT4" -> "DYN_INT4"
                "DYNAMIC_INT8" -> "DYN_INT8"
                else -> upper
            }
        }
        val fmt = LocalModelFormat.fromFilename(filename)
        if (fmt != null && fmt.isLiteRt) {
            return "LITERT"
        }
        return "UNKNOWN"
    }

    @JvmStatic
    fun inferThinkingSupport(repoId: String?, filename: String?): Boolean {
        val curated = findCuratedByRepo(repoId)
        if (curated != null) {
            return curated.thinking
        }
        val s = "${repoId ?: ""} ${filename ?: ""}".lowercase(Locale.US)
        return s.contains("qwen3") || s.contains("r1") || s.contains("thinking") ||
            s.contains("reasoning") || s.contains("qwq") || s.contains("gemma-4")
    }

    @JvmStatic
    fun inferVisionSupport(repoId: String?, filename: String?): Boolean {
        val curated = findCuratedByRepo(repoId)
        if (curated != null) {
            return curated.vision
        }
        val s = "${repoId ?: ""} ${filename ?: ""}".lowercase(Locale.US)
        return s.contains("mmproj") || s.contains("vision") || s.contains("-vl") ||
            s.contains("_vl") || s.contains("llava")
    }

    /**
     * Estimates memory footprint including model weights, KV cache (for default device context),
     * and runtime/compute buffers, plus realistic live MemAvailable and storage checks.
     */
    @JvmStatic
    fun computeCompatibility(fileBytes: Long, totalRamMb: Long, availRamMb: Long, freeStorageMb: Long): JSONObject {
        val defaultCtx = LocalModelStore.defaultContextSizeForRam(totalRamMb)
        return computeCompatibility(
            fileBytes, totalRamMb, availRamMb, freeStorageMb,
            defaultCtx, LocalModelStore.DEFAULT_KV_CACHE_QUANT
        )
    }

    @JvmStatic
    fun computeCompatibility(
        fileBytes: Long,
        totalRamMb: Long,
        availRamMb: Long,
        freeStorageMb: Long,
        contextSize: Int,
        kvCacheQuant: String?
    ): JSONObject {
        val out = JSONObject()
        try {
            val fileMb = maxOf(1L, (fileBytes + MB - 1) / MB)
            val safeCtx = if (contextSize > 0) contextSize else LocalModelStore.defaultContextSizeForRam(totalRamMb)
            val kvCacheMb = LocalLlmManager.estimateKvCacheMb(fileBytes, safeCtx, kvCacheQuant)
            val estimatedRamMb = LocalLlmManager.estimateRequiredRamMb(fileBytes, safeCtx, kvCacheQuant)
            val requiredStorageMb = fileMb + 512L
            val storageOk = freeStorageMb <= 0L || freeStorageMb >= requiredStorageMb

            val availHardCeilingMb = if (availRamMb > 0L) {
                maxOf(availRamMb + 1024L, Math.round(availRamMb * 1.45))
            } else {
                Long.MAX_VALUE
            }

            val level: String
            var warning = ""
            if (!storageOk) {
                level = "too_large"
                warning = "Not enough free storage (need ~$requiredStorageMb MB, have $freeStorageMb MB)."
            } else if (totalRamMb > 0L && estimatedRamMb > (totalRamMb * 0.72).toLong()) {
                level = "too_large"
                warning = "Estimated RAM (~$estimatedRamMb MB incl. $kvCacheMb MB KV @$safeCtx) " +
                    "exceeds safe capacity for $totalRamMb MB RAM."
            } else if (availRamMb > 0L && estimatedRamMb > availHardCeilingMb) {
                level = "too_large"
                warning = "Estimated RAM (~$estimatedRamMb MB incl. $kvCacheMb MB KV @$safeCtx) " +
                    "exceeds available RAM ($availRamMb MB) and may trigger Force Close (LMK)."
            } else if ((totalRamMb > 0L && estimatedRamMb > (totalRamMb * 0.55).toLong()) ||
                (availRamMb > 0L && estimatedRamMb > availRamMb)
            ) {
                level = "tight"
                warning = "Memory will be tight (~$estimatedRamMb MB incl. $kvCacheMb MB KV @$safeCtx). " +
                    "Close background apps or lower context size."
            } else {
                level = "compatible"
            }

            out.put("level", level)
            out.put("estimatedRamMb", estimatedRamMb)
            out.put("kvCacheMb", kvCacheMb)
            out.put("contextSize", safeCtx)
            out.put("storageOk", storageOk)
            out.put("warning", warning)
        } catch (_: Exception) {
        }
        return out
    }

    @JvmStatic
    fun normalizeSearchFormatFilter(formatFilter: String?): String {
        return when (formatFilter?.trim()?.lowercase(Locale.US)) {
            "litert", "litertlm", "litert-lm", "npu" -> "litert"
            "gguf" -> "gguf"
            else -> "all"
        }
    }

    @JvmStatic
    internal fun buildSearchUrls(query: String?, formatFilter: String?): List<Pair<String, String>> {
        val q = query?.trim() ?: ""
        val normFmt = normalizeSearchFormatFilter(formatFilter)
        val encoded = if (q.isNotEmpty()) "&search=" + URLEncoder.encode(q, "UTF-8") else ""
        val urls = ArrayList<Pair<String, String>>(3)
        if (normFmt == "litert" || normFmt == "all") {
            val limit = if (normFmt == "litert") 25 else 15
            urls.add("litert-lm" to "https://huggingface.co/api/models?filter=litert-lm&sort=downloads&direction=-1&limit=$limit$encoded")
            if (normFmt == "litert" && q.isNotEmpty()) {
                urls.add("litert" to "https://huggingface.co/api/models?filter=litert&sort=downloads&direction=-1&limit=10$encoded")
            }
        }
        if (normFmt == "gguf" || normFmt == "all") {
            val limit = if (normFmt == "gguf") 25 else 18
            urls.add("gguf" to "https://huggingface.co/api/models?filter=gguf&sort=downloads&direction=-1&limit=$limit$encoded")
        }
        return urls
    }

    @JvmStatic
    fun searchModels(query: String?, hfToken: String?): JSONObject {
        return searchModels(query, hfToken, "all")
    }

    @JvmStatic
    fun searchModels(query: String?, hfToken: String?, formatFilter: String?): JSONObject {
        val result = JSONObject()
        val normFmt = normalizeSearchFormatFilter(formatFilter)
        try {
            val q = query?.trim() ?: ""
            val merged = LinkedHashMap<String, JSONObject>()
            var lastError: Exception? = null
            var anySucceeded = false

            // Direct owner/repo lookup when user pastes an exact Hugging Face repo ID
            if (validateRepoId(q)) {
                try {
                    val repoBody = fetchHubJson("https://huggingface.co/api/models/$q", hfToken)
                    val repoItem = JSONObject(repoBody)
                    val parsed = parseSearchRepoItem(repoItem, "")
                    if (parsed != null) {
                        merged[parsed.optString("repoId")] = parsed
                        anySucceeded = true
                    }
                } catch (_: Exception) {
                }
            }

            for ((sourceTag, url) in buildSearchUrls(q, normFmt)) {
                try {
                    val body = fetchHubJson(url, hfToken)
                    val raw = JSONArray(body)
                    anySucceeded = true
                    for (i in 0 until raw.length()) {
                        val item = raw.optJSONObject(i) ?: continue
                        val m = parseSearchRepoItem(item, sourceTag) ?: continue
                        val id = m.optString("repoId")
                        val existing = merged[id]
                        if (existing == null) {
                            merged[id] = m
                        } else {
                            // Merge format tags if repo appears under multiple HF filters
                            if (m.optBoolean("npuReady", false)) {
                                existing.put("npuReady", true)
                            }
                            val existingFmt = existing.optString("formatHint", "")
                            val nextFmt = m.optString("formatHint", "")
                            if (existingFmt.isEmpty() && nextFmt.isNotEmpty()) {
                                existing.put("formatHint", nextFmt)
                            }
                        }
                    }
                } catch (e: Exception) {
                    lastError = e
                }
            }

            if (!anySucceeded && lastError != null) {
                throw lastError
            }

            val sorted = ArrayList(merged.values)
            sorted.sortWith(Comparator { a, b ->
                val exactA = validateRepoId(q) && a.optString("repoId").equals(q, ignoreCase = true)
                val exactB = validateRepoId(q) && b.optString("repoId").equals(q, ignoreCase = true)
                if (exactA != exactB) {
                    if (exactA) -1 else 1
                } else {
                    b.optLong("downloads", 0L).compareTo(a.optLong("downloads", 0L))
                }
            })

            val models = JSONArray()
            for (m in sorted) {
                models.put(m)
            }
            result.put("ok", true)
            result.put("query", q)
            result.put("format", normFmt)
            result.put("models", models)
        } catch (e: Exception) {
            try {
                result.put("ok", false)
                val errMsg = if (e is JSONException) {
                    "Invalid JSON response from Hugging Face API."
                } else {
                    LocalModelStore.redactSecret(e.message, hfToken, "Search failed")
                }
                result.put("error", errMsg)
                result.put("models", JSONArray())
            } catch (_: Exception) {
            }
        }
        return result
    }

    internal fun parseSearchRepoItem(item: JSONObject, sourceTag: String): JSONObject? {
        val id = item.optString("id", item.optString("modelId", "")).trim()
        if (!validateRepoId(id)) {
            return null
        }
        val libName = item.optString("library_name", "").trim().lowercase(Locale.US)
        val tagsArr = item.optJSONArray("tags")
        var hasLiteRtTag = libName == "litert-lm" || libName == "litert" || sourceTag == "litert-lm" || sourceTag == "litert"
        var hasGgufTag = libName == "gguf" || sourceTag == "gguf"
        if (tagsArr != null) {
            for (j in 0 until tagsArr.length()) {
                val t = tagsArr.optString(j, "").trim().lowercase(Locale.US)
                if (t == "litert-lm" || t == "litertlm" || t == "litert") hasLiteRtTag = true
                if (t == "gguf") hasGgufTag = true
            }
        }
        if (id.lowercase(Locale.US).startsWith("litert-community/") || id.lowercase(Locale.US).contains("litert")) {
            hasLiteRtTag = true
        }
        val formatHint = when {
            hasLiteRtTag && hasGgufTag -> "multi"
            hasLiteRtTag -> "litertlm"
            hasGgufTag -> "gguf"
            else -> ""
        }
        val m = JSONObject()
        m.put("repoId", id)
        m.put("id", id)
        m.put("downloads", item.optLong("downloads", 0L))
        m.put("likes", item.optLong("likes", 0L))
        m.put("gated", item.optBoolean("gated", false))
        m.put("private", item.optBoolean("private", false))
        m.put("lastModified", item.optString("lastModified", ""))
        m.put("libraryName", libName)
        m.put("formatHint", formatHint)
        m.put("npuReady", hasLiteRtTag)
        m.put("curated", findCuratedByRepo(id) != null)
        return m
    }

    /**
     * Lists all supported local model files (`.litertlm`, `.litert`, `.gguf`) in a Hugging Face repo.
     * Kept under the existing `listRepoGgufFiles` name for bridge compatibility while also
     * exposed as [listRepoModelFiles].
     */
    @JvmStatic
    fun listRepoGgufFiles(
        repoId: String?,
        hfToken: String?,
        totalRamMb: Long,
        availRamMb: Long,
        freeStorageMb: Long
    ): JSONObject = listRepoModelFiles(repoId, hfToken, totalRamMb, availRamMb, freeStorageMb)

    @JvmStatic
    fun listRepoModelFiles(
        repoId: String?,
        hfToken: String?,
        totalRamMb: Long,
        availRamMb: Long,
        freeStorageMb: Long
    ): JSONObject {
        val result = JSONObject()
        try {
            if (!validateRepoId(repoId)) {
                result.put("ok", false)
                result.put("error", "Invalid Hugging Face repository ID.")
                result.put("files", JSONArray())
                return result
            }
            val cleanRepo = repoId!!.trim()
            val apiUrl = "https://huggingface.co/api/models/$cleanRepo?blobs=true"
            val body = fetchHubJson(apiUrl, hfToken)
            val repo = JSONObject(body)
            val npuVendor = LocalAcceleratorDetector.detectHardwareNpu().vendor
            return parseRepoModelFilesJson(cleanRepo, repo, totalRamMb, availRamMb, freeStorageMb, npuVendor)
        } catch (e: Exception) {
            try {
                result.put("ok", false)
                val errMsg = if (e is JSONException) {
                    "Invalid JSON response from Hugging Face API."
                } else {
                    LocalModelStore.redactSecret(e.message, hfToken, "Failed to list repo files")
                }
                result.put("error", errMsg)
                result.put("files", JSONArray())
            } catch (_: Exception) {
            }
        }
        return result
    }

    @JvmStatic
    internal fun parseRepoModelFilesJson(
        cleanRepo: String,
        repo: JSONObject,
        totalRamMb: Long,
        availRamMb: Long,
        freeStorageMb: Long,
        deviceNpuVendor: String = ""
    ): JSONObject {
        val result = JSONObject()
        val siblings = repo.optJSONArray("siblings")
        val parsed = ArrayList<JSONObject>()
        if (siblings != null) {
            for (i in 0 until siblings.length()) {
                val sib = siblings.optJSONObject(i) ?: continue
                val rfilename = sib.optString("rfilename", "").trim()
                if (!validateModelFilename(rfilename)) {
                    continue
                }
                val baseNameLower = rfilename.substringAfterLast('/').lowercase(Locale.US)
                // Skip multimodal projector helper files from primary model selection.
                if (baseNameLower.startsWith("mmproj")) {
                    continue
                }
                val fmt = LocalModelFormat.fromFilename(rfilename) ?: continue
                val targetHint = LocalModelFormat.parseArtifactTargetHint(rfilename, fmt)
                var sizeBytes = sib.optLong("size", -1L)
                if (sizeBytes <= 0L) {
                    val lfs = sib.optJSONObject("lfs")
                    if (lfs != null) {
                        sizeBytes = lfs.optLong("size", 0L)
                    }
                }
                val sizeMb = if (sizeBytes > 0L) maxOf(1L, (sizeBytes + MB - 1) / MB) else 0L
                val fObj = JSONObject()
                fObj.put("repoId", cleanRepo)
                fObj.put("filename", rfilename)
                fObj.put("format", fmt.id)
                fObj.put("engine", fmt.engine)
                fObj.put("npuReady", fmt.isLiteRt && targetHint.androidCompatible)
                fObj.put("targetLabel", targetHint.targetLabel)
                fObj.put("targetVendor", targetHint.targetVendor)
                fObj.put("acceleratorHint", targetHint.acceleratorHint)
                fObj.put("androidCompatible", targetHint.androidCompatible)
                fObj.put("sizeBytes", maxOf(0L, sizeBytes))
                fObj.put("sizeMb", sizeMb)
                fObj.put("quantization", extractQuantizationTag(rfilename))
                fObj.put("thinking", inferThinkingSupport(cleanRepo, rfilename))
                fObj.put("vision", inferVisionSupport(cleanRepo, rfilename))
                fObj.put("downloadUrl", buildDownloadUrl(cleanRepo, rfilename))
                fObj.put(
                    "compatibility",
                    computeCompatibility(maxOf(0L, sizeBytes), totalRamMb, availRamMb, freeStorageMb)
                )
                parsed.add(fObj)
            }
        }
        val normVendor = deviceNpuVendor.trim().lowercase(Locale.US)
        parsed.sortWith(Comparator { a, b ->
            val rankA = computeFileSortRank(a, normVendor)
            val rankB = computeFileSortRank(b, normVendor)
            if (rankA != rankB) {
                rankA.compareTo(rankB)
            } else {
                a.optLong("sizeBytes", 0L).compareTo(b.optLong("sizeBytes", 0L))
            }
        })
        val files = JSONArray()
        for (f in parsed) {
            files.put(f)
        }
        result.put("ok", true)
        result.put("repoId", cleanRepo)
        result.put("gated", repo.optBoolean("gated", false))
        result.put("files", files)
        return result
    }

    private fun computeFileSortRank(f: JSONObject, deviceNpuVendor: String): Int {
        val androidCompat = f.optBoolean("androidCompatible", true)
        if (!androidCompat) return 50
        val fmt = f.optString("format", "gguf")
        val targetVendor = f.optString("targetVendor", "any")
        val quant = f.optString("quantization", "")
        if (fmt == "litertlm" || fmt == "litert") {
            return when {
                deviceNpuVendor.isNotEmpty() && targetVendor == deviceNpuVendor -> 0
                targetVendor == "any" && f.optString("acceleratorHint") == "npu" -> 1
                targetVendor == "any" -> 2
                else -> 10
            }
        }
        return if (quant == "Q4_K_M") 3 else 5
    }

    @Throws(IOException::class)
    private fun fetchHubJson(urlStr: String, hfToken: String?): String {
        return fetchHubJson(urlStr, hfToken, RedirectValidator { url -> isAllowedDownloadRedirectUrl(url) })
    }

    @JvmStatic
    @Throws(IOException::class)
    internal fun fetchHubJson(initialUrl: String?, hfToken: String?, validator: RedirectValidator?): String {
        if (initialUrl == null || !isSafeHeaderOrUrl(initialUrl)) {
            throw IOException("Blocked invalid Hugging Face URL.")
        }
        var currentUrl = initialUrl.trim()
        val initialHost = extractHostLower(currentUrl)
        val cleanToken = hfToken?.trim() ?: ""
        var sendAuth = cleanToken.isNotEmpty() && isSafeHeaderOrUrl(cleanToken)

        var conn: HttpURLConnection? = null
        var input: InputStream? = null
        try {
            var code = -1
            for (hop in 0..MAX_REDIRECTS) {
                if (validator != null && !validator.isAllowed(currentUrl)) {
                    throw IOException("Blocked non-allowlisted Hugging Face URL.")
                }
                conn = URL(currentUrl).openConnection() as HttpURLConnection
                conn.instanceFollowRedirects = false
                conn.requestMethod = "GET"
                conn.connectTimeout = HUB_CONNECT_TIMEOUT_MS
                conn.readTimeout = HUB_READ_TIMEOUT_MS
                conn.setRequestProperty("Accept", "application/json")
                conn.setRequestProperty("User-Agent", "Paragrav-Android/2.0")
                val currentHost = extractHostLower(currentUrl)
                if (sendAuth && initialHost != null && initialHost == currentHost) {
                    conn.setRequestProperty("Authorization", "Bearer $cleanToken")
                }

                code = conn.responseCode
                if (code == 301 || code == 302 || code == 303 || code == 307 || code == 308) {
                    val location = conn.getHeaderField("Location")
                    conn.disconnect()
                    conn = null
                    if (hop == MAX_REDIRECTS) {
                        throw IOException("Too many redirects from Hugging Face API.")
                    }
                    if (location.isNullOrBlank() || !isSafeHeaderOrUrl(location)) {
                        throw IOException("Redirect missing or invalid Location header.")
                    }
                    val nextUrl = try {
                        URI.create(currentUrl).resolve(location.trim()).toString()
                    } catch (_: IllegalArgumentException) {
                        throw IOException("Invalid redirect Location header.")
                    }
                    if (validator != null && !validator.isAllowed(nextUrl)) {
                        throw IOException("Blocked disallowed Hugging Face redirect URL.")
                    }
                    val nextHost = extractHostLower(nextUrl)
                    if (initialHost == null || initialHost != nextHost) {
                        sendAuth = false
                    }
                    currentUrl = nextUrl
                    continue
                }
                break
            }

            if (code == 401 || code == 403) {
                throw IOException(
                    "Hugging Face returned HTTP $code. This repository may be gated — add a valid HF token in settings."
                )
            }
            if (code < 200 || code >= 300) {
                throw IOException("Hugging Face API returned HTTP $code")
            }
            val activeConn = conn ?: throw IOException("Hugging Face connection unavailable.")
            input = activeConn.inputStream
            val bos = ByteArrayOutputStream()
            val buf = ByteArray(8192)
            var total = 0
            while (true) {
                val n = input.read(buf)
                if (n == -1) break
                total += n
                if (total > MAX_HUB_RESPONSE_BYTES) {
                    throw IOException("Hugging Face response exceeded size limit.")
                }
                bos.write(buf, 0, n)
            }
            return String(bos.toByteArray(), StandardCharsets.UTF_8)
        } finally {
            if (input != null) {
                try {
                    input.close()
                } catch (_: IOException) {
                }
            }
            conn?.disconnect()
        }
    }

    private fun isSafeHeaderOrUrl(value: String?): Boolean {
        if (value == null) {
            return false
        }
        for (i in 0 until value.length) {
            val c = value[i]
            if (c == '\r' || c == '\n' || c == '\u0000') {
                return false
            }
        }
        return true
    }

    private fun extractHostLower(urlStr: String): String? {
        return try {
            val u = URI.create(urlStr)
            u.host?.lowercase(Locale.US)
        } catch (_: Exception) {
            null
        }
    }
}

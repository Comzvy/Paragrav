package com.paragrav.ai.local

import android.app.ActivityManager
import android.content.Context
import android.os.Build
import android.os.StatFs
import android.system.Os
import android.util.Log
import org.json.JSONArray
import org.json.JSONObject
import java.io.BufferedReader
import java.io.ByteArrayOutputStream
import java.io.File
import java.io.FileInputStream
import java.io.FileOutputStream
import java.io.FileReader
import java.io.IOException
import java.io.InputStream
import java.io.OutputStream
import java.net.HttpURLConnection
import java.net.URI
import java.net.URL
import java.nio.charset.StandardCharsets
import java.nio.file.Files
import java.nio.file.StandardCopyOption
import java.util.Locale
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.LinkedBlockingQueue
import java.util.concurrent.ThreadFactory
import java.util.concurrent.ThreadPoolExecutor
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicInteger
import java.util.regex.Pattern

/**
 * Local GGUF model storage, atomic 0600 config persistence (with hfToken redaction),
 * device resource inspection, and resumable Hugging Face downloader.
 */
object LocalModelStore {

    private const val TAG = "LocalModelStore"
    private const val MAX_REDIRECTS = 5
    private const val MAX_CONFIG_BYTES = 2 * 1024 * 1024
    private const val CONNECT_TIMEOUT_MS = 15_000
    private const val READ_TIMEOUT_MS = 60_000
    private const val PROGRESS_THROTTLE_MS = 250L
    private const val MB = 1024L * 1024L
    private const val MODE_0600 = 0x180 // POSIX 0600 (owner read/write only)

    const val DEFAULT_PORT = 45272
    const val DEFAULT_IDLE_TIMEOUT_SEC = 300
    const val DEFAULT_MAX_LOCAL_TOOLS = 24
    const val DEFAULT_REASONING_BUDGET = 0
    const val DEFAULT_KV_CACHE_QUANT = "q8_0"
    const val DEFAULT_BACKEND = "cpu"

    private val NON_SLUG_PATTERN: Pattern = Pattern.compile("[^a-z0-9._-]+")
    private val MULTI_DOT_PATTERN: Pattern = Pattern.compile("\\.{2,}")
    private val MULTI_DASH_PATTERN: Pattern = Pattern.compile("-{2,}")
    private val EDGE_PUNCT_PATTERN: Pattern = Pattern.compile("^[._-]+|[._-]+$")
    private val SAFE_MODEL_ID_PATTERN: Pattern = Pattern.compile("^[A-Za-z0-9][A-Za-z0-9._-]*$")

    private val CONFIG_LOCK = Any()
    private val ACTIVE_CANCEL_FLAGS = ConcurrentHashMap<String, AtomicBoolean>()
    private val ACTIVE_PROGRESS = ConcurrentHashMap<String, JSONObject>()

    private val DOWNLOAD_THREAD_SEQ = AtomicInteger(1)
    private val DOWNLOAD_EXECUTOR: ThreadPoolExecutor = ThreadPoolExecutor(
        0,
        2,
        60L,
        TimeUnit.SECONDS,
        LinkedBlockingQueue(),
        ThreadFactory { r ->
            Thread(r, "AgyHfDownload-${DOWNLOAD_THREAD_SEQ.getAndIncrement()}").apply {
                isDaemon = true
            }
        }
    )

    internal fun interface LogSink {
        fun onLog(level: String, message: String)
    }

    @Volatile
    @JvmField
    internal var testLogSink: LogSink? = null

    private fun safeLogW(msg: String) {
        testLogSink?.onLog("W", msg)
        try {
            Log.w(TAG, msg)
        } catch (_: Throwable) {
            // Pure-JVM unit tests use android.jar stubs where android.util.Log throws RuntimeException("Stub!").
        }
    }

    private fun safeLogE(msg: String) {
        testLogSink?.onLog("E", msg)
        try {
            Log.e(TAG, msg)
        } catch (_: Throwable) {
        }
    }

    interface DownloadListener {
        fun onProgress(modelId: String, downloadedBytes: Long, totalBytes: Long, bytesPerSec: Double)
        fun onComplete(modelId: String, modelRecord: JSONObject)
        fun onError(modelId: String, error: String?, cancelled: Boolean)
    }

    internal fun interface RedirectValidator {
        fun isAllowed(url: String): Boolean
    }

    class DeviceResources @JvmOverloads constructor(
        @JvmField val totalRamMb: Long,
        @JvmField val availRamMb: Long,
        @JvmField val freeStorageMb: Long,
        @JvmField val cpuCores: Int,
        @JvmField val npuDetected: Boolean = false,
        @JvmField val npuName: String = "NPU",
        @JvmField val npuVendor: String = "unknown",
        @JvmField val npuKind: String = "none",
        @JvmField val socModel: String = ""
    ) {
        fun toJson(): JSONObject {
            val obj = JSONObject()
            try {
                obj.put("totalRamMb", totalRamMb)
                obj.put("availRamMb", availRamMb)
                obj.put("freeStorageMb", freeStorageMb)
                obj.put("cpuCores", cpuCores)
                obj.put("npuDetected", npuDetected)
                obj.put("npuName", npuName)
                obj.put("npuVendor", npuVendor)
                obj.put("npuKind", npuKind)
                obj.put("socModel", socModel)
            } catch (_: Exception) {
            }
            return obj
        }
    }

    internal class ProcMemInfo(
        @JvmField val totalRamMb: Long,
        @JvmField val availRamMb: Long,
        @JvmField val swapFreeMb: Long
    )

    @JvmStatic
    fun getModelsDir(context: Context): File = getModelsDir(context.filesDir)

    @JvmStatic
    internal fun getModelsDir(filesDir: File): File {
        val dir = File(filesDir, "local_models")
        if (!dir.exists()) {
            dir.mkdirs()
        }
        return dir
    }

    @JvmStatic
    fun getConfigFile(context: Context): File = getConfigFile(context.filesDir)

    @JvmStatic
    internal fun getConfigFile(filesDir: File): File {
        val configDir = File(File(filesDir, ".gemini"), "config")
        if (!configDir.exists()) {
            configDir.mkdirs()
        }
        return File(configDir, "local_llm_config.json")
    }

    @JvmStatic
    fun defaultContextSizeForRam(totalRamMb: Long): Int {
        return if (totalRamMb in 1L..9000L) 8192 else 16384
    }

    @JvmStatic
    fun defaultThreads(): Int {
        val procs = Runtime.getRuntime().availableProcessors()
        return maxOf(2, minOf(6, procs - 2))
    }

    /**
     * Generates a safe filesystem/model slug from repoId and filename.
     * Rejects path traversal attempts.
     */
    @JvmStatic
    fun makeLocalModelId(repoId: String?, filename: String?): String {
        if (!HuggingFaceCatalog.validateRepoId(repoId)) {
            throw IllegalArgumentException("Invalid repoId: $repoId")
        }
        if (!HuggingFaceCatalog.validateGgufFilename(filename)) {
            throw IllegalArgumentException("Invalid GGUF filename: $filename")
        }
        var base = filename!!.trim()
        if (base.lowercase(Locale.US).endsWith(".gguf")) {
            base = base.substring(0, base.length - 5)
        }
        val raw = "${repoId!!.trim()}--$base".lowercase(Locale.US)
        var slug = NON_SLUG_PATTERN.matcher(raw).replaceAll("-")
        slug = MULTI_DOT_PATTERN.matcher(slug).replaceAll(".")
        slug = MULTI_DASH_PATTERN.matcher(slug).replaceAll("-")
        slug = EDGE_PUNCT_PATTERN.matcher(slug).replaceAll("")
        if (slug.isEmpty() || slug.contains("..") || slug.contains("/") || slug.contains("\\")) {
            throw IllegalArgumentException("Could not derive safe model ID")
        }
        if (slug.length > 140) {
            slug = slug.substring(0, 140)
        }
        return slug
    }

    @JvmStatic
    fun isSafeModelId(modelId: String?): Boolean {
        if (modelId == null) {
            return false
        }
        val s = modelId.trim()
        if (s.isEmpty() || s.length > 160) {
            return false
        }
        if (s.contains("..") || s.contains("/") || s.contains("\\") || s.indexOf('\u0000') >= 0) {
            return false
        }
        return SAFE_MODEL_ID_PATTERN.matcher(s).matches()
    }

    @JvmStatic
    fun getModelFile(context: Context, modelId: String?): File = getModelFile(context.filesDir, modelId)

    @JvmStatic
    internal fun getModelFile(filesDir: File, modelId: String?): File {
        if (!isSafeModelId(modelId)) {
            throw IllegalArgumentException("Unsafe modelId: $modelId")
        }
        return File(getModelsDir(filesDir), "${modelId!!.trim()}.gguf")
    }

    @JvmStatic
    fun isValidGgufHeader(file: File?): Boolean {
        if (file == null || !file.isFile || file.length() < 4L) {
            return false
        }
        return try {
            FileInputStream(file).use { fis ->
                val magic = ByteArray(4)
                var read = 0
                while (read < 4) {
                    val n = fis.read(magic, read, 4 - read)
                    if (n < 0) return false
                    read += n
                }
                magic[0] == 'G'.code.toByte() &&
                    magic[1] == 'G'.code.toByte() &&
                    magic[2] == 'U'.code.toByte() &&
                    magic[3] == 'F'.code.toByte()
            }
        } catch (_: IOException) {
            false
        }
    }

    @JvmStatic
    fun readDeviceResources(context: Context?): DeviceResources {
        return readDeviceResources(context, null)
    }

    internal fun readDeviceResources(context: Context?, cachedProcMem: ProcMemInfo?): DeviceResources {
        var totalRamMb = 0L
        var availRamMb = 0L
        var freeStorageMb = 0L
        val cpuCores = maxOf(1, Runtime.getRuntime().availableProcessors())

        if (context != null) {
            try {
                val am = context.getSystemService(Context.ACTIVITY_SERVICE) as? ActivityManager
                if (am != null) {
                    val mi = ActivityManager.MemoryInfo()
                    am.getMemoryInfo(mi)
                    if (mi.totalMem > 0L) {
                        totalRamMb = mi.totalMem / MB
                    }
                    if (mi.availMem > 0L) {
                        availRamMb = mi.availMem / MB
                    }
                }
            } catch (_: Throwable) {
            }
        }

        if (totalRamMb <= 0L || availRamMb <= 0L) {
            val procMem = cachedProcMem ?: readProcMemInfoSnapshot()
            if (totalRamMb <= 0L) {
                totalRamMb = procMem.totalRamMb
            }
            if (availRamMb <= 0L) {
                availRamMb = procMem.availRamMb
            }
        }

        val targetDir = context?.filesDir ?: File(".")
        try {
            val sf = StatFs(targetDir.absolutePath)
            val availBytes = sf.availableBytes
            if (availBytes > 0L) {
                freeStorageMb = availBytes / MB
            }
        } catch (_: Throwable) {
        }

        if (freeStorageMb <= 0L) {
            try {
                val usable = targetDir.usableSpace
                if (usable > 0L) {
                    freeStorageMb = usable / MB
                }
            } catch (_: Throwable) {
            }
        }

        val npuHw = LocalAcceleratorDetector.detectHardwareNpu()
        return DeviceResources(
            totalRamMb = totalRamMb,
            availRamMb = availRamMb,
            freeStorageMb = freeStorageMb,
            cpuCores = cpuCores,
            npuDetected = npuHw.detected,
            npuName = npuHw.name,
            npuVendor = npuHw.vendor,
            npuKind = npuHw.kind,
            socModel = npuHw.socModel
        )
    }

    /**
     * Reads `MemTotal`, `MemAvailable`, `MemFree`, and `SwapFree` in a single pass
     * over `/proc/meminfo` with zero regex splits.
     */
    internal fun readProcMemInfoSnapshot(): ProcMemInfo {
        var totalKb = 0L
        var availKb = 0L
        var freeKb = 0L
        var swapFreeKb = 0L
        var foundCount = 0
        try {
            BufferedReader(FileReader("/proc/meminfo"), 4096).use { br ->
                while (true) {
                    val line = br.readLine() ?: break
                    when {
                        line.startsWith("MemTotal:") -> {
                            totalKb = parseMemInfoKb(line)
                            foundCount++
                        }
                        line.startsWith("MemAvailable:") -> {
                            availKb = parseMemInfoKb(line)
                            foundCount++
                        }
                        line.startsWith("MemFree:") -> {
                            freeKb = parseMemInfoKb(line)
                            foundCount++
                        }
                        line.startsWith("SwapFree:") -> {
                            swapFreeKb = parseMemInfoKb(line)
                            foundCount++
                        }
                    }
                    if (foundCount >= 4) break
                }
            }
        } catch (_: Throwable) {
        }
        val resolvedAvailKb = if (availKb > 0L) availKb else freeKb
        return ProcMemInfo(totalKb / 1024L, resolvedAvailKb / 1024L, swapFreeKb / 1024L)
    }

    /**
     * Reads `SwapFree` (in MB) from `/proc/meminfo`, or `0` if unavailable.
     */
    @JvmStatic
    fun readSwapFreeMb(): Long {
        return readProcMemInfoSnapshot().swapFreeMb
    }

    private fun parseMemInfoKb(line: String): Long {
        val len = line.length
        var i = line.indexOf(':')
        if (i < 0) return 0L
        i++
        while (i < len && (line[i] == ' ' || line[i] == '\t')) {
            i++
        }
        var value = 0L
        var hasDigit = false
        while (i < len) {
            val c = line[i]
            if (c in '0'..'9') {
                value = value * 10L + (c - '0')
                hasDigit = true
                i++
            } else {
                break
            }
        }
        return if (hasDigit) value else 0L
    }

    @JvmStatic
    fun loadConfig(context: Context): JSONObject {
        val res = readDeviceResources(context)
        return loadConfig(context.filesDir, res.totalRamMb)
    }

    @JvmStatic
    internal fun loadConfig(filesDir: File, totalRamMb: Long): JSONObject {
        synchronized(CONFIG_LOCK) {
            var cfg = JSONObject()
            val f = getConfigFile(filesDir)
            if (f.isFile && f.length() > 0L) {
                try {
                    val raw = readFileUtf8(f)
                    if (raw.trim().isNotEmpty()) {
                        cfg = JSONObject(raw)
                    }
                } catch (e: Exception) {
                    // Never log e.getMessage(): JSONTokener.syntaxError embeds raw file content including hfToken.
                    safeLogW("Failed to parse local_llm_config.json (${e.javaClass.simpleName}), using defaults.")
                    cfg = JSONObject()
                }
            }
            return applyDefaults(cfg, totalRamMb)
        }
    }

    @JvmStatic
    fun saveConfig(context: Context, cfg: JSONObject?): Boolean {
        val res = readDeviceResources(context)
        return saveConfig(context.filesDir, cfg, res.totalRamMb)
    }

    @JvmStatic
    internal fun saveConfig(filesDir: File, cfg: JSONObject?, totalRamMb: Long): Boolean {
        synchronized(CONFIG_LOCK) {
            return try {
                val normalized = applyDefaults(
                    if (cfg != null) JSONObject(cfg.toString()) else JSONObject(),
                    totalRamMb
                )
                val target = getConfigFile(filesDir)
                writeAtomicPrivateFile(target, normalized.toString(2).toByteArray(StandardCharsets.UTF_8))
                true
            } catch (e: Exception) {
                safeLogE("Failed to save local_llm_config.json (${e.javaClass.simpleName})")
                false
            }
        }
    }

    private fun applyDefaults(cfg: JSONObject, totalRamMb: Long): JSONObject {
        try {
            if (!cfg.has("port")) cfg.put("port", DEFAULT_PORT)
            if (!cfg.has("contextSize")) cfg.put("contextSize", defaultContextSizeForRam(totalRamMb))
            if (!cfg.has("threads")) cfg.put("threads", defaultThreads())
            if (!cfg.has("kvCacheQuant")) cfg.put("kvCacheQuant", DEFAULT_KV_CACHE_QUANT)
            if (!cfg.has("backend")) cfg.put("backend", DEFAULT_BACKEND)
            if (!cfg.has("idleTimeoutSec")) cfg.put("idleTimeoutSec", DEFAULT_IDLE_TIMEOUT_SEC)
            if (!cfg.has("compactLocalPrompt")) cfg.put("compactLocalPrompt", true)
            if (!cfg.has("maxLocalTools")) cfg.put("maxLocalTools", DEFAULT_MAX_LOCAL_TOOLS)
            if (!cfg.has("reasoningBudget")) cfg.put("reasoningBudget", DEFAULT_REASONING_BUDGET)
            if (!cfg.has("activeModelId")) cfg.put("activeModelId", "")
            if (!cfg.has("hfToken")) cfg.put("hfToken", "")
            if (!cfg.has("models") || cfg.optJSONArray("models") == null) {
                cfg.put("models", JSONArray())
            }

            // Clamp numeric bounds safely
            var port = cfg.optInt("port", DEFAULT_PORT)
            if (port < 1024 || port > 65535) port = DEFAULT_PORT
            cfg.put("port", port)

            var ctx = cfg.optInt("contextSize", defaultContextSizeForRam(totalRamMb))
            if (ctx < 1024) ctx = 1024
            if (ctx > 131072) ctx = 131072
            cfg.put("contextSize", ctx)

            var threads = cfg.optInt("threads", defaultThreads())
            if (threads < 1) threads = 1
            if (threads > 16) threads = 16
            cfg.put("threads", threads)

            var idle = cfg.optInt("idleTimeoutSec", DEFAULT_IDLE_TIMEOUT_SEC)
            if (idle < 0) idle = 0
            cfg.put("idleTimeoutSec", idle)

            var maxTools = cfg.optInt("maxLocalTools", DEFAULT_MAX_LOCAL_TOOLS)
            if (maxTools < 4) maxTools = 4
            if (maxTools > 128) maxTools = 128
            cfg.put("maxLocalTools", maxTools)

            var reasoningBudget = cfg.optInt("reasoningBudget", DEFAULT_REASONING_BUDGET)
            if (reasoningBudget < -1) reasoningBudget = -1
            if (reasoningBudget > 32768) reasoningBudget = 32768
            cfg.put("reasoningBudget", reasoningBudget)

            var backend = cfg.optString("backend", DEFAULT_BACKEND).trim().lowercase(Locale.US)
            if (!isValidBackend(backend)) {
                backend = DEFAULT_BACKEND
            }
            cfg.put("backend", backend)

            var kv = cfg.optString("kvCacheQuant", DEFAULT_KV_CACHE_QUANT).trim().lowercase(Locale.US)
            if ("f16" != kv && "q8_0" != kv && "q4_0" != kv) {
                kv = DEFAULT_KV_CACHE_QUANT
            }
            cfg.put("kvCacheQuant", kv)
        } catch (_: Exception) {
        }
        return cfg
    }

    /**
     * Updates settings while preserving an existing hfToken on blank input
     * unless `clearHfToken: true` is explicitly provided.
     */
    @JvmStatic
    fun updateSettings(context: Context, patch: JSONObject?): JSONObject {
        val res = readDeviceResources(context)
        return updateSettings(context.filesDir, patch, res.totalRamMb)
    }

    @JvmStatic
    internal fun updateSettings(filesDir: File, patch: JSONObject?, totalRamMb: Long): JSONObject {
        synchronized(CONFIG_LOCK) {
            val cfg = loadConfig(filesDir, totalRamMb)
            if (patch == null) {
                return cfg
            }
            try {
                if (patch.has("port")) cfg.put("port", patch.optInt("port", cfg.optInt("port", DEFAULT_PORT)))
                if (patch.has("contextSize")) cfg.put("contextSize", patch.optInt("contextSize", cfg.optInt("contextSize")))
                if (patch.has("threads")) cfg.put("threads", patch.optInt("threads", cfg.optInt("threads")))
                if (patch.has("kvCacheQuant")) cfg.put("kvCacheQuant", patch.optString("kvCacheQuant", DEFAULT_KV_CACHE_QUANT))
                if (patch.has("backend")) cfg.put("backend", patch.optString("backend", DEFAULT_BACKEND))
                if (patch.has("idleTimeoutSec")) cfg.put("idleTimeoutSec", patch.optInt("idleTimeoutSec", DEFAULT_IDLE_TIMEOUT_SEC))
                if (patch.has("compactLocalPrompt")) cfg.put("compactLocalPrompt", patch.optBoolean("compactLocalPrompt", true))
                if (patch.has("maxLocalTools")) cfg.put("maxLocalTools", patch.optInt("maxLocalTools", DEFAULT_MAX_LOCAL_TOOLS))
                if (patch.has("reasoningBudget")) cfg.put("reasoningBudget", patch.optInt("reasoningBudget", DEFAULT_REASONING_BUDGET))
                if (patch.has("activeModelId")) {
                    val nextActive = patch.optString("activeModelId", "").trim()
                    if (nextActive.isEmpty() || isSafeModelId(nextActive)) {
                        cfg.put("activeModelId", nextActive)
                    }
                }
                if (patch.optBoolean("clearHfToken", false)) {
                    cfg.put("hfToken", "")
                } else if (patch.has("hfToken")) {
                    val candidate = patch.optString("hfToken", "").trim()
                    if (candidate.isNotEmpty() && isSafeHeaderValue(candidate)) {
                        cfg.put("hfToken", candidate)
                    }
                }
                saveConfig(filesDir, cfg, totalRamMb)
            } catch (e: Exception) {
                safeLogE("Failed to update settings (${e.javaClass.simpleName})")
            }
            return loadConfig(filesDir, totalRamMb)
        }
    }

    /**
     * Returns a redacted settings JSON object with `hasHfToken` only — never exposes `hfToken`.
     */
    @JvmStatic
    fun toRedactedSettingsJson(cfg: JSONObject?): JSONObject {
        val out = JSONObject()
        if (cfg == null) {
            return out
        }
        try {
            out.put("port", cfg.optInt("port", DEFAULT_PORT))
            out.put("contextSize", cfg.optInt("contextSize", 8192))
            out.put("threads", cfg.optInt("threads", defaultThreads()))
            out.put("kvCacheQuant", cfg.optString("kvCacheQuant", DEFAULT_KV_CACHE_QUANT))
            out.put("backend", cfg.optString("backend", DEFAULT_BACKEND))
            out.put("idleTimeoutSec", cfg.optInt("idleTimeoutSec", DEFAULT_IDLE_TIMEOUT_SEC))
            out.put("compactLocalPrompt", cfg.optBoolean("compactLocalPrompt", true))
            out.put("maxLocalTools", cfg.optInt("maxLocalTools", DEFAULT_MAX_LOCAL_TOOLS))
            out.put("reasoningBudget", cfg.optInt("reasoningBudget", DEFAULT_REASONING_BUDGET))
            out.put("activeModelId", cfg.optString("activeModelId", ""))
            val tok = cfg.optString("hfToken", "").trim()
            out.put("hasHfToken", tok.isNotEmpty())
        } catch (_: Exception) {
        }
        return out
    }

    @JvmStatic
    fun isValidBackend(backend: String?): Boolean {
        val norm = backend?.trim()?.lowercase(Locale.US) ?: return false
        return norm == "cpu" || norm == "vulkan" || norm == "opencl" || norm == "npu"
    }

    @JvmStatic
    fun getHfToken(context: Context): String {
        val cfg = loadConfig(context)
        return cfg.optString("hfToken", "").trim()
    }

    @JvmStatic
    fun getDownloadedModels(context: Context): JSONArray {
        return getDownloadedModels(context.filesDir, readDeviceResources(context).totalRamMb)
    }

    @JvmStatic
    internal fun getDownloadedModels(filesDir: File, totalRamMb: Long): JSONArray {
        val cfg = loadConfig(filesDir, totalRamMb)
        val stored = cfg.optJSONArray("models")
        val valid = JSONArray()
        if (stored == null) {
            return valid
        }
        for (i in 0 until stored.length()) {
            val m = stored.optJSONObject(i) ?: continue
            val modelId = m.optString("id", "").trim()
            if (!isSafeModelId(modelId)) {
                continue
            }
            val f = getModelFile(filesDir, modelId)
            if (f.isFile && f.length() > 0L) {
                try {
                    val copy = JSONObject(m.toString())
                    copy.put("filePath", f.absolutePath)
                    copy.put("sizeBytes", f.length())
                    copy.put("sizeMb", maxOf(1L, (f.length() + MB - 1) / MB))
                    valid.put(copy)
                } catch (_: Exception) {
                }
            }
        }
        return valid
    }

    @JvmStatic
    fun findDownloadedModel(context: Context, modelId: String?): JSONObject? {
        if (!isSafeModelId(modelId)) {
            return null
        }
        val cleanId = modelId!!.trim()
        val models = getDownloadedModels(context)
        for (i in 0 until models.length()) {
            val m = models.optJSONObject(i)
            if (m != null && cleanId == m.optString("id", "")) {
                return m
            }
        }
        return null
    }

    @JvmStatic
    fun upsertDownloadedModel(context: Context, modelRecord: JSONObject?) {
        val res = readDeviceResources(context)
        upsertDownloadedModel(context.filesDir, modelRecord, res.totalRamMb)
    }

    @JvmStatic
    internal fun upsertDownloadedModel(filesDir: File, modelRecord: JSONObject?, totalRamMb: Long) {
        if (modelRecord == null) {
            return
        }
        val id = modelRecord.optString("id", "").trim()
        if (!isSafeModelId(id)) {
            return
        }
        synchronized(CONFIG_LOCK) {
            val cfg = loadConfig(filesDir, totalRamMb)
            val oldArr = cfg.optJSONArray("models")
            val newArr = JSONArray()
            var replaced = false
            if (oldArr != null) {
                for (i in 0 until oldArr.length()) {
                    val m = oldArr.optJSONObject(i) ?: continue
                    if (id == m.optString("id", "")) {
                        newArr.put(modelRecord)
                        replaced = true
                    } else {
                        newArr.put(m)
                    }
                }
            }
            if (!replaced) {
                newArr.put(modelRecord)
            }
            try {
                cfg.put("models", newArr)
                if (cfg.optString("activeModelId", "").trim().isEmpty()) {
                    cfg.put("activeModelId", id)
                }
            } catch (_: Exception) {
            }
            saveConfig(filesDir, cfg, totalRamMb)
        }
    }

    @JvmStatic
    fun deleteModel(context: Context, modelId: String?): Boolean {
        val res = readDeviceResources(context)
        return deleteModel(context.filesDir, modelId, res.totalRamMb)
    }

    @JvmStatic
    internal fun deleteModel(filesDir: File, modelId: String?, totalRamMb: Long): Boolean {
        if (!isSafeModelId(modelId)) {
            return false
        }
        val cleanId = modelId!!.trim()
        cancelDownload(cleanId)
        val modelFile = getModelFile(filesDir, cleanId)
        val partFile = File(modelFile.absolutePath + ".part")
        var deletedAny = false
        if (modelFile.exists()) {
            deletedAny = modelFile.delete() || deletedAny
        }
        if (partFile.exists()) {
            deletedAny = partFile.delete() || deletedAny
        }
        synchronized(CONFIG_LOCK) {
            val cfg = loadConfig(filesDir, totalRamMb)
            val oldArr = cfg.optJSONArray("models")
            val newArr = JSONArray()
            var nextActive = ""
            var removed = false
            if (oldArr != null) {
                for (i in 0 until oldArr.length()) {
                    val m = oldArr.optJSONObject(i) ?: continue
                    val mid = m.optString("id", "")
                    if (cleanId == mid) {
                        removed = true
                    } else {
                        newArr.put(m)
                        if (nextActive.isEmpty()) {
                            nextActive = mid
                        }
                    }
                }
            }
            try {
                cfg.put("models", newArr)
                if (cleanId == cfg.optString("activeModelId", "")) {
                    cfg.put("activeModelId", nextActive)
                }
            } catch (_: Exception) {
            }
            saveConfig(filesDir, cfg, totalRamMb)
            return deletedAny || removed
        }
    }

    @JvmStatic
    fun getActiveDownloadsSnapshot(): JSONArray {
        val arr = JSONArray()
        for (progress in ACTIVE_PROGRESS.values) {
            arr.put(progress)
        }
        return arr
    }

    @JvmStatic
    fun cancelDownload(modelId: String?): Boolean {
        if (modelId.isNullOrBlank()) {
            return false
        }
        val flag = ACTIVE_CANCEL_FLAGS[modelId.trim()]
        if (flag != null) {
            flag.set(true)
            return true
        }
        return false
    }

    @JvmStatic
    fun downloadModelAsync(context: Context, spec: JSONObject?, listener: DownloadListener?) {
        val repoId = spec?.optString("repoId", "")?.trim() ?: ""
        val filename = spec?.optString("filename", "")?.trim() ?: ""
        val modelId: String = try {
            makeLocalModelId(repoId, filename)
        } catch (e: IllegalArgumentException) {
            listener?.onError("", e.message, false)
            return
        }

        val cancelFlag = AtomicBoolean(false)
        val existing = ACTIVE_CANCEL_FLAGS.putIfAbsent(modelId, cancelFlag)
        if (existing != null) {
            listener?.onError(modelId, "Download already in progress for $modelId", false)
            return
        }

        val hfToken = getHfToken(context)
        val targetFile = getModelFile(context, modelId)
        val downloadUrl = HuggingFaceCatalog.buildDownloadUrl(repoId, filename)

        DOWNLOAD_EXECUTOR.execute {
            try {
                val totalBytes = downloadToFile(
                    downloadUrl,
                    targetFile,
                    hfToken,
                    cancelFlag,
                    RedirectValidator { url -> HuggingFaceCatalog.isAllowedDownloadRedirectUrl(url) },
                    object : DownloadListener {
                        override fun onProgress(
                            ignored: String,
                            downloaded: Long,
                            total: Long,
                            bps: Double
                        ) {
                            val p = JSONObject()
                            try {
                                p.put("modelId", modelId)
                                p.put("repoId", repoId)
                                p.put("filename", filename)
                                p.put("downloadedBytes", downloaded)
                                p.put("totalBytes", total)
                                p.put("bytesPerSec", bps)
                            } catch (_: Exception) {
                            }
                            ACTIVE_PROGRESS[modelId] = p
                            listener?.onProgress(modelId, downloaded, total, bps)
                        }

                        override fun onComplete(ignored: String, rec: JSONObject) {}
                        override fun onError(ignored: String, error: String?, cancelled: Boolean) {}
                    }
                )

                val record = JSONObject()
                record.put("id", modelId)
                record.put("repoId", repoId)
                record.put("filename", filename)
                var displayName = spec?.optString("displayName", "")?.trim() ?: ""
                if (displayName.isEmpty()) {
                    val curated = HuggingFaceCatalog.findCuratedByRepo(repoId)
                    displayName = curated?.displayName ?: filename.replace(".gguf", "")
                }
                record.put("displayName", displayName)
                record.put("filePath", targetFile.absolutePath)
                record.put("sizeBytes", if (totalBytes > 0L) totalBytes else targetFile.length())
                record.put("sizeMb", maxOf(1L, (targetFile.length() + MB - 1) / MB))
                record.put("quantization", HuggingFaceCatalog.extractQuantizationTag(filename))
                record.put(
                    "supportsThinking",
                    if (spec != null && spec.has("thinking")) {
                        spec.optBoolean("thinking")
                    } else {
                        HuggingFaceCatalog.inferThinkingSupport(repoId, filename)
                    }
                )
                record.put(
                    "supportsImages",
                    if (spec != null && spec.has("vision")) {
                        spec.optBoolean("vision")
                    } else {
                        HuggingFaceCatalog.inferVisionSupport(repoId, filename)
                    }
                )
                record.put("downloadedAt", System.currentTimeMillis())

                upsertDownloadedModel(context, record)
                listener?.onComplete(modelId, record)
            } catch (_: DownloadCancelledException) {
                listener?.onError(modelId, "Download cancelled", true)
            } catch (e: Exception) {
                listener?.onError(modelId, redactSecret(e.message, hfToken, "Download failed"), false)
            } finally {
                ACTIVE_PROGRESS.remove(modelId)
                ACTIVE_CANCEL_FLAGS.remove(modelId, cancelFlag)
            }
        }
    }

    internal class DownloadCancelledException : IOException("Download cancelled")

    /**
     * Resumable download into `targetFile + ".part"` with manual redirect allowlisting,
     * Authorization header stripping on cross-host redirects, GGUF magic verification, and atomic rename.
     */
    @JvmStatic
    @Throws(IOException::class)
    internal fun downloadToFile(
        initialUrl: String,
        targetFile: File,
        hfToken: String?,
        cancelFlag: AtomicBoolean?,
        validator: RedirectValidator?,
        progressListener: DownloadListener?
    ): Long {
        val parent = targetFile.parentFile
        if (parent != null && !parent.exists()) {
            parent.mkdirs()
        }
        val partFile = File(targetFile.absolutePath + ".part")
        var offset = if (partFile.isFile) partFile.length() else 0L

        var currentUrl = initialUrl
        val initialHost = extractHostLower(initialUrl)
        val cleanToken = hfToken?.trim() ?: ""
        var sendAuth = cleanToken.isNotEmpty() && isSafeHeaderValue(cleanToken)

        var conn: HttpURLConnection? = null
        try {
            var responseCode = -1
            for (hop in 0..MAX_REDIRECTS) {
                if (cancelFlag != null && cancelFlag.get()) {
                    throw DownloadCancelledException()
                }
                if (validator != null && !validator.isAllowed(currentUrl)) {
                    throw IOException("Blocked disallowed download URL.")
                }
                conn = URL(currentUrl).openConnection() as HttpURLConnection
                conn.instanceFollowRedirects = false
                conn.connectTimeout = CONNECT_TIMEOUT_MS
                conn.readTimeout = READ_TIMEOUT_MS
                conn.requestMethod = "GET"
                conn.setRequestProperty("User-Agent", "Paragrav-Android/2.0")
                val currentHost = extractHostLower(currentUrl)
                if (sendAuth && initialHost != null && initialHost == currentHost) {
                    conn.setRequestProperty("Authorization", "Bearer $cleanToken")
                }
                if (offset > 0L) {
                    conn.setRequestProperty("Range", "bytes=$offset-")
                }

                responseCode = conn.responseCode
                if (responseCode == 301 || responseCode == 302 || responseCode == 303 ||
                    responseCode == 307 || responseCode == 308
                ) {
                    val location = conn.getHeaderField("Location")
                    conn.disconnect()
                    conn = null
                    if (hop == MAX_REDIRECTS) {
                        throw IOException("Too many redirects while downloading model.")
                    }
                    if (location.isNullOrBlank() || !isSafeHeaderValue(location)) {
                        throw IOException("Redirect missing or invalid Location header.")
                    }
                    val nextUrl = try {
                        URI.create(currentUrl).resolve(location.trim()).toString()
                    } catch (_: IllegalArgumentException) {
                        throw IOException("Invalid redirect Location header.")
                    }
                    if (validator != null && !validator.isAllowed(nextUrl)) {
                        throw IOException("Blocked disallowed redirect URL.")
                    }
                    val nextHost = extractHostLower(nextUrl)
                    if (initialHost == null || initialHost != nextHost) {
                        // Never leak HF Bearer token to third-party/CDN hosts.
                        sendAuth = false
                    }
                    currentUrl = nextUrl
                    continue
                }
                break
            }

            if (responseCode == 401 || responseCode == 403) {
                throw IOException(
                    "Access denied (HTTP $responseCode). This model may be gated on Hugging Face — configure a valid HF token and accept the model license."
                )
            }
            if (responseCode == 416 && offset > 0L) {
                // Assume partial file is already complete; verify GGUF header below.
                if (isValidGgufHeader(partFile)) {
                    moveAtomically(partFile, targetFile)
                    return targetFile.length()
                } else {
                    partFile.delete()
                    throw IOException("Existing partial file was corrupted and removed. Please retry download.")
                }
            }
            if (responseCode != 200 && responseCode != 206) {
                throw IOException("Download failed with HTTP $responseCode")
            }

            val append = responseCode == 206 && offset > 0L
            if (!append) {
                offset = 0L
            }
            val activeConn = conn ?: throw IOException("Download connection unavailable.")
            val contentLength = getContentLengthLongSafe(activeConn)
            val totalBytes = if (contentLength > 0L) offset + contentLength else -1L

            val input: InputStream = activeConn.inputStream
            val fos = FileOutputStream(partFile, append)
            try {
                val buffer = ByteArray(64 * 1024)
                var downloaded = offset
                val startMs = System.currentTimeMillis()
                var lastEmitMs = 0L
                var bytesSinceStart = 0L
                while (true) {
                    val n = input.read(buffer)
                    if (n == -1) break
                    if (cancelFlag != null && cancelFlag.get()) {
                        throw DownloadCancelledException()
                    }
                    fos.write(buffer, 0, n)
                    downloaded += n
                    bytesSinceStart += n
                    val now = System.currentTimeMillis()
                    if (progressListener != null && now - lastEmitMs >= PROGRESS_THROTTLE_MS) {
                        val elapsedSec = maxOf(0.001, (now - startMs) / 1000.0)
                        progressListener.onProgress("", downloaded, totalBytes, bytesSinceStart / elapsedSec)
                        lastEmitMs = now
                    }
                }
                fos.flush()
                try {
                    fos.fd.sync()
                } catch (_: IOException) {
                }
                if (progressListener != null) {
                    val elapsedSec = maxOf(0.001, (System.currentTimeMillis() - startMs) / 1000.0)
                    progressListener.onProgress("", downloaded, totalBytes, bytesSinceStart / elapsedSec)
                }
            } finally {
                try {
                    fos.close()
                } catch (_: IOException) {
                }
                try {
                    input.close()
                } catch (_: IOException) {
                }
            }

            if (!isValidGgufHeader(partFile)) {
                partFile.delete()
                throw IOException("Downloaded file is not a valid GGUF binary (bad magic header).")
            }

            moveAtomically(partFile, targetFile)
            return targetFile.length()
        } finally {
            conn?.disconnect()
        }
    }

    private fun getContentLengthLongSafe(conn: HttpURLConnection): Long {
        try {
            if (Build.VERSION.SDK_INT >= 24 || Build.VERSION.SDK_INT == 0) {
                return conn.contentLengthLong
            }
        } catch (_: Throwable) {
        }
        val cl = conn.getHeaderField("Content-Length")
        if (cl != null) {
            try {
                return cl.trim().toLong()
            } catch (_: NumberFormatException) {
            }
        }
        return -1L
    }

    private fun extractHostLower(urlStr: String): String? {
        return try {
            val u = URI.create(urlStr)
            u.host?.lowercase(Locale.US)
        } catch (_: Exception) {
            null
        }
    }

    /**
     * Atomically writes sensitive file contents with 0600 permissions applied BEFORE writing bytes.
     */
    @JvmStatic
    @Throws(IOException::class)
    internal fun writeAtomicPrivateFile(target: File, data: ByteArray) {
        val parent = target.parentFile
        if (parent != null && !parent.exists()) {
            parent.mkdirs()
        }
        val tmp = File(parent, "${target.name}.tmp.${System.nanoTime()}")
        if (!tmp.createNewFile()) {
            throw IOException("Could not create temp file: ${tmp.name}")
        }
        applyMode0600(tmp)
        val fos = FileOutputStream(tmp)
        try {
            fos.write(data)
            fos.flush()
            try {
                fos.fd.sync()
            } catch (_: IOException) {
            }
        } catch (e: IOException) {
            try {
                fos.close()
            } catch (_: IOException) {
            }
            tmp.delete()
            throw e
        }
        fos.close()
        moveAtomically(tmp, target)
        applyMode0600(target)
    }

    private fun applyMode0600(file: File) {
        var applied = false
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.LOLLIPOP) {
            try {
                Os.chmod(file.absolutePath, MODE_0600)
                applied = true
            } catch (_: Throwable) {
                // Pure-JVM unit tests lack android.system.Os implementation.
            }
        }
        if (!applied) {
            try {
                file.setReadable(false, false)
                file.setWritable(false, false)
                file.setExecutable(false, false)
                file.setReadable(true, true)
                file.setWritable(true, true)
            } catch (_: Throwable) {
            }
        }
    }

    private object NioMoveHelper {
        fun tryAtomicMove(src: File, dest: File): Boolean {
            return try {
                Files.move(
                    src.toPath(),
                    dest.toPath(),
                    StandardCopyOption.REPLACE_EXISTING,
                    StandardCopyOption.ATOMIC_MOVE
                )
                true
            } catch (_: Throwable) {
                false
            }
        }
    }

    @Throws(IOException::class)
    private fun moveAtomically(src: File, dest: File) {
        // Prefer POSIX atomic rename (API 21+) on Android before touching java.nio.file (API 26+).
        // Guard on SDK_INT >= 21 so AGP mockable android.jar (isReturnDefaultValues=true, SDK_INT==0)
        // does not silently no-op Os.rename during JVM unit tests.
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.LOLLIPOP) {
            try {
                Os.rename(src.absolutePath, dest.absolutePath)
                if (dest.exists() && !src.exists()) {
                    return
                }
            } catch (_: Throwable) {
                // Cross-mount moves fall back below.
            }
        }
        if ((Build.VERSION.SDK_INT == 0 || Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) &&
            NioMoveHelper.tryAtomicMove(src, dest)
        ) {
            return
        }
        if (dest.exists()) {
            dest.delete()
        }
        if (!src.renameTo(dest)) {
            FileInputStream(src).use { input ->
                FileOutputStream(dest).use { out ->
                    val buf = ByteArray(32 * 1024)
                    while (true) {
                        val n = input.read(buf)
                        if (n == -1) break
                        out.write(buf, 0, n)
                    }
                    out.flush()
                }
            }
            src.delete()
        }
    }

    private fun isSafeHeaderValue(value: String?): Boolean {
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

    @JvmStatic
    internal fun redactSecret(message: String?, secret: String?, fallback: String): String {
        if (message.isNullOrBlank()) {
            return fallback
        }
        var out = message
        if (!secret.isNullOrBlank()) {
            out = out.replace(secret.trim(), "[REDACTED]")
        }
        return out
    }

    @Throws(IOException::class)
    private fun readFileUtf8(file: File): String {
        FileInputStream(file).use { fis ->
            val bos = ByteArrayOutputStream()
            val buf = ByteArray(8192)
            var total = 0
            while (true) {
                val n = fis.read(buf)
                if (n == -1) break
                total += n
                if (total > MAX_CONFIG_BYTES) {
                    throw IOException("Config file exceeds size limit.")
                }
                bos.write(buf, 0, n)
            }
            return String(bos.toByteArray(), StandardCharsets.UTF_8)
        }
    }
}

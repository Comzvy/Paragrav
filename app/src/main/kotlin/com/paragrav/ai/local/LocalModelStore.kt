package com.paragrav.ai.local

import android.annotation.TargetApi
import android.app.ActivityManager
import android.content.Context
import android.net.Uri
import android.os.Build
import android.os.Environment
import android.os.Looper
import android.os.StatFs
import android.system.Os
import android.system.OsConstants
import android.util.Log
import com.paragrav.util.AppFileProvider
import com.paragrav.util.DocumentsContractHelper
import com.paragrav.util.PathSafety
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
import java.net.HttpURLConnection
import java.net.URI
import java.net.URL
import java.nio.charset.StandardCharsets
import java.nio.file.Files
import java.nio.file.StandardCopyOption
import java.security.MessageDigest
import java.util.Locale
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.LinkedBlockingQueue
import java.util.concurrent.ThreadFactory
import java.util.concurrent.ThreadPoolExecutor
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicInteger
import java.util.concurrent.atomic.AtomicReference
import java.util.regex.Pattern

/**
 * Local model storage & registry for `.gguf`, `.litertlm`, and `.litert` models:
 * - Atomic 0600 config persistence (with hfToken redaction)
 * - Resumable Hugging Face downloads with format-aware header verification
 * - Zero-copy internal-storage linking (`/storage/emulated/0/...`) + SAF import fallback
 * - Strict deletion safety: removing a linked internal-storage model NEVER deletes the user's file!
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
    const val DEFAULT_LITERT_BACKEND = "npu"
    const val DEFAULT_PERF_PRESET = "auto"
    const val DEFAULT_GPU_LAYERS = -1
    const val DEFAULT_THREADS_BATCH = 0
    const val DEFAULT_BATCH_SIZE = 512
    const val DEFAULT_UBATCH_SIZE = 256
    const val DEFAULT_FLASH_ATTN = "auto"
    const val DEFAULT_CACHE_REUSE = 256
    const val DEFAULT_MMAP_MODE = "auto"
    const val DEFAULT_MLOCK = false

    const val SOURCE_HUGGINGFACE = "huggingface"
    const val SOURCE_LOCAL_STORAGE = "local_storage"
    const val SOURCE_IMPORTED_COPY = "imported_copy"

    private val NON_SLUG_PATTERN: Pattern = Pattern.compile("[^a-z0-9._-]+")
    private val MULTI_DOT_PATTERN: Pattern = Pattern.compile("\\.{2,}")
    private val MULTI_DASH_PATTERN: Pattern = Pattern.compile("-{2,}")
    private val EDGE_PUNCT_PATTERN: Pattern = Pattern.compile("^[._-]+|[._-]+$")
    private val SAFE_MODEL_ID_PATTERN: Pattern = Pattern.compile("^[A-Za-z0-9][A-Za-z0-9._-]*$")

    private val CONFIG_LOCK = Any()
    private val ACTIVE_CANCEL_FLAGS = ConcurrentHashMap<String, AtomicBoolean>()
    private val ACTIVE_CONNECTIONS = ConcurrentHashMap<String, AtomicReference<HttpURLConnection?>>()
    private val ACTIVE_PROGRESS = ConcurrentHashMap<String, JSONObject>()

    private val DOWNLOAD_THREAD_SEQ = AtomicInteger(1)
    private val DOWNLOAD_EXECUTOR: ThreadPoolExecutor = ThreadPoolExecutor(
        2,
        2,
        60L,
        TimeUnit.SECONDS,
        LinkedBlockingQueue(),
        ThreadFactory { r ->
            Thread(r, "AgyHfDownload-${DOWNLOAD_THREAD_SEQ.getAndIncrement()}").apply {
                isDaemon = true
            }
        }
    ).apply {
        allowCoreThreadTimeOut(true)
    }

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

    data class DeleteModelResult(
        @JvmField val ok: Boolean,
        @JvmField val removedFromRegistry: Boolean,
        @JvmField val deletedManagedFile: Boolean,
        @JvmField val preservedExternalFile: Boolean,
        @JvmField val externalPath: String = ""
    )

    class DeviceResources @JvmOverloads constructor(
        @JvmField val totalRamMb: Long,
        @JvmField val availRamMb: Long,
        @JvmField val freeStorageMb: Long,
        @JvmField val cpuCores: Int,
        @JvmField val npuDetected: Boolean = false,
        @JvmField val npuName: String = "NPU",
        @JvmField val npuVendor: String = "unknown",
        @JvmField val npuKind: String = "none",
        @JvmField val socModel: String = "",
        @JvmField val perfCores: Int = 0,
        @JvmField val primeCores: Int = 0,
        @JvmField val maxCpuFreqMhz: Int = 0,
        @JvmField val cpuFeatures: List<String> = emptyList(),
        @JvmField val swapFreeMb: Long = 0L,
        @JvmField val recommendedThreads: Int = defaultThreads(),
        @JvmField val recommendedCtxSize: Int = defaultContextSizeForRam(totalRamMb),
        @JvmField val recommendedBatchSize: Int = if (totalRamMb >= 8192L) 512 else 256,
        @JvmField val recommendedUbatchSize: Int = if (totalRamMb >= 8192L) 256 else 128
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
                obj.put("perfCores", perfCores)
                obj.put("primeCores", primeCores)
                obj.put("maxCpuFreqMhz", maxCpuFreqMhz)
                val featArr = JSONArray()
                for (f in cpuFeatures) featArr.put(f)
                obj.put("cpuFeatures", featArr)
                obj.put("swapFreeMb", swapFreeMb)
                obj.put("recommendedThreads", recommendedThreads)
                obj.put("recommendedCtxSize", recommendedCtxSize)
                obj.put("recommendedBatchSize", recommendedBatchSize)
                obj.put("recommendedUbatchSize", recommendedUbatchSize)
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
        return try {
            val rec = LocalAcceleratorDetector.detectCpuHardware().recommendedThreads
            if (rec > 0) rec else {
                val procs = Runtime.getRuntime().availableProcessors()
                maxOf(2, minOf(4, procs))
            }
        } catch (_: Throwable) {
            val procs = Runtime.getRuntime().availableProcessors()
            maxOf(2, minOf(4, procs))
        }
    }

    /**
     * Generates a safe filesystem/model slug from repoId and filename (`.gguf`, `.litertlm`, `.litert`).
     * Rejects path traversal attempts.
     */
    @JvmStatic
    fun makeLocalModelId(repoId: String?, filename: String?): String {
        if (!HuggingFaceCatalog.validateRepoId(repoId)) {
            throw IllegalArgumentException("Invalid repoId: $repoId")
        }
        if (!HuggingFaceCatalog.validateModelFilename(filename)) {
            throw IllegalArgumentException("Invalid model filename: $filename")
        }
        val fmt = LocalModelFormat.fromFilename(filename)
            ?: throw IllegalArgumentException("Unsupported model format: $filename")
        val base = LocalModelFormat.stripExtension(filename!!.trim().replace('/', '-'))
        val raw = "${repoId!!.trim()}--$base".lowercase(Locale.US)
        val suffix = if (fmt == LocalModelFormat.GGUF) "" else "-${fmt.id}"
        return sanitizeSlug(raw + suffix)
    }

    /**
     * Generates a safe deterministic model slug for a local-storage model file.
     */
    @JvmStatic
    fun makeExternalModelId(canonicalPath: String, filename: String): String {
        val fmt = LocalModelFormat.fromFilename(filename)
            ?: throw IllegalArgumentException("Unsupported model format: $filename")
        val base = LocalModelFormat.stripExtension(filename.trim())
        val shortHash = sha256Hex(canonicalPath.toByteArray(StandardCharsets.UTF_8)).take(8)
        val raw = "local--$base-${fmt.id}-$shortHash".lowercase(Locale.US)
        return sanitizeSlug(raw)
    }

    private fun sanitizeSlug(raw: String): String {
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

    private fun sha256Hex(bytes: ByteArray): String {
        val digest = MessageDigest.getInstance("SHA-256").digest(bytes)
        val chars = "0123456789abcdef".toCharArray()
        val out = CharArray(digest.size * 2)
        for (i in digest.indices) {
            val v = digest[i].toInt() and 0xFF
            out[i * 2] = chars[v ushr 4]
            out[i * 2 + 1] = chars[v and 0x0F]
        }
        return String(out)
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
    @JvmOverloads
    fun getModelFile(context: Context, modelId: String?, format: LocalModelFormat = LocalModelFormat.GGUF): File =
        getModelFile(context.filesDir, modelId, format)

    @JvmStatic
    @JvmOverloads
    internal fun getModelFile(
        filesDir: File,
        modelId: String?,
        format: LocalModelFormat = LocalModelFormat.GGUF
    ): File {
        if (!isSafeModelId(modelId)) {
            throw IllegalArgumentException("Unsafe modelId: $modelId")
        }
        return File(getModelsDir(filesDir), "${modelId!!.trim()}${format.extension}")
    }

    @JvmStatic
    fun resolveFormatForRecord(record: JSONObject?): LocalModelFormat {
        if (record == null) return LocalModelFormat.GGUF
        val fmtId = record.optString("format", "")
        val filename = record.optString("filename", record.optString("filePath", ""))
        return LocalModelFormat.fromFileOrRecord(filename, fmtId)
    }

    @JvmStatic
    fun isExternalLinkedRecord(record: JSONObject?): Boolean {
        if (record == null) return false
        val src = record.optString("source", SOURCE_HUGGINGFACE).trim().lowercase(Locale.US)
        if (src == SOURCE_LOCAL_STORAGE) return true
        if (record.has("managedFile") && !record.optBoolean("managedFile", true)) return true
        return false
    }

    /**
     * Resolves the on-disk file for a registered model record (supporting both managed
     * app-private downloads and zero-copy linked external-storage models).
     */
    @JvmStatic
    fun resolveModelFile(context: Context, record: JSONObject?): File? =
        resolveModelFile(context.filesDir, record)

    @JvmStatic
    internal fun resolveModelFile(filesDir: File, record: JSONObject?): File? {
        if (record == null) return null
        val id = record.optString("id", "").trim()
        if (!isSafeModelId(id)) return null
        val fmt = resolveFormatForRecord(record)

        if (isExternalLinkedRecord(record)) {
            val extPath = record.optString("externalPath", "").trim()
                .ifEmpty { record.optString("filePath", "").trim() }
            if (extPath.isEmpty()) return null
            val f = File(extPath)
            return if (f.isFile && f.length() > 0L) f else null
        }

        val primary = getModelFile(filesDir, id, fmt)
        if (primary.isFile && primary.length() > 0L) {
            return primary
        }
        // Fallback across known extensions if a legacy record omitted `format`
        for (candidateFmt in LocalModelFormat.values()) {
            if (candidateFmt == fmt) continue
            val cand = getModelFile(filesDir, id, candidateFmt)
            if (cand.isFile && cand.length() > 0L) {
                return cand
            }
        }
        return null
    }

    @JvmStatic
    fun isValidGgufHeader(file: File?): Boolean =
        LocalModelFormat.isValidModelHeader(file, LocalModelFormat.GGUF)

    @JvmStatic
    fun isValidModelHeader(file: File?, format: LocalModelFormat): Boolean =
        LocalModelFormat.isValidModelHeader(file, format)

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
        val cpuHw = LocalAcceleratorDetector.detectCpuHardware()
        val procMem = cachedProcMem ?: readProcMemInfoSnapshot()
        return DeviceResources(
            totalRamMb = totalRamMb,
            availRamMb = availRamMb,
            freeStorageMb = freeStorageMb,
            cpuCores = cpuCores,
            npuDetected = npuHw.detected,
            npuName = npuHw.name,
            npuVendor = npuHw.vendor,
            npuKind = npuHw.kind,
            socModel = npuHw.socModel,
            perfCores = cpuHw.perfCores,
            primeCores = cpuHw.primeCores,
            maxCpuFreqMhz = cpuHw.maxCpuFreqMhz,
            cpuFeatures = cpuHw.features,
            swapFreeMb = procMem.swapFreeMb,
            recommendedThreads = cpuHw.recommendedThreads,
            recommendedCtxSize = defaultContextSizeForRam(totalRamMb),
            recommendedBatchSize = if (totalRamMb >= 8192L) 512 else 256,
            recommendedUbatchSize = if (totalRamMb >= 8192L) 256 else 128
        )
    }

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

    @JvmStatic
    fun readSwapFreeMb(): Long = readProcMemInfoSnapshot().swapFreeMb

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
            if (!cfg.has("liteRtBackend")) cfg.put("liteRtBackend", DEFAULT_LITERT_BACKEND)
            if (!cfg.has("perfPreset")) cfg.put("perfPreset", DEFAULT_PERF_PRESET)
            if (!cfg.has("gpuLayers")) cfg.put("gpuLayers", DEFAULT_GPU_LAYERS)
            if (!cfg.has("threadsBatch")) cfg.put("threadsBatch", DEFAULT_THREADS_BATCH)
            if (!cfg.has("batchSize")) cfg.put("batchSize", DEFAULT_BATCH_SIZE)
            if (!cfg.has("ubatchSize")) cfg.put("ubatchSize", DEFAULT_UBATCH_SIZE)
            if (!cfg.has("flashAttn")) cfg.put("flashAttn", DEFAULT_FLASH_ATTN)
            if (!cfg.has("cacheReuse")) cfg.put("cacheReuse", DEFAULT_CACHE_REUSE)
            if (!cfg.has("mmapMode")) cfg.put("mmapMode", DEFAULT_MMAP_MODE)
            if (!cfg.has("mlock")) cfg.put("mlock", DEFAULT_MLOCK)
            if (!cfg.has("idleTimeoutSec")) cfg.put("idleTimeoutSec", DEFAULT_IDLE_TIMEOUT_SEC)
            if (!cfg.has("compactLocalPrompt")) cfg.put("compactLocalPrompt", true)
            if (!cfg.has("maxLocalTools")) cfg.put("maxLocalTools", DEFAULT_MAX_LOCAL_TOOLS)
            if (!cfg.has("reasoningBudget")) cfg.put("reasoningBudget", DEFAULT_REASONING_BUDGET)
            if (!cfg.has("activeModelId")) cfg.put("activeModelId", "")
            if (!cfg.has("hfToken")) cfg.put("hfToken", "")
            if (!cfg.has("models") || cfg.optJSONArray("models") == null) {
                cfg.put("models", JSONArray())
            }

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

            var liteRtBackend = cfg.optString("liteRtBackend", DEFAULT_LITERT_BACKEND).trim().lowercase(Locale.US)
            if (!isValidLiteRtBackend(liteRtBackend)) {
                liteRtBackend = DEFAULT_LITERT_BACKEND
            }
            cfg.put("liteRtBackend", liteRtBackend)

            var kv = cfg.optString("kvCacheQuant", DEFAULT_KV_CACHE_QUANT).trim().lowercase(Locale.US)
            if ("f16" != kv && "q8_0" != kv && "q4_0" != kv) {
                kv = DEFAULT_KV_CACHE_QUANT
            }
            cfg.put("kvCacheQuant", kv)

            var preset = cfg.optString("perfPreset", DEFAULT_PERF_PRESET).trim().lowercase(Locale.US)
            if (!isValidPerfPreset(preset)) preset = DEFAULT_PERF_PRESET
            cfg.put("perfPreset", preset)

            cfg.put("gpuLayers", clampGpuLayers(cfg.optInt("gpuLayers", DEFAULT_GPU_LAYERS)))
            var tb = cfg.optInt("threadsBatch", DEFAULT_THREADS_BATCH)
            if (tb < 0) tb = 0
            if (tb > 16) tb = 16
            cfg.put("threadsBatch", tb)

            val bs = clampBatchSize(cfg.optInt("batchSize", DEFAULT_BATCH_SIZE))
            val ubs = clampUbatchSize(cfg.optInt("ubatchSize", DEFAULT_UBATCH_SIZE), bs)
            cfg.put("batchSize", bs)
            cfg.put("ubatchSize", ubs)
            cfg.put("cacheReuse", clampCacheReuse(cfg.optInt("cacheReuse", DEFAULT_CACHE_REUSE)))

            val rawFa = cfg.opt("flashAttn")
            val faNorm = when (rawFa) {
                is Boolean -> if (rawFa) "on" else "off"
                is String -> rawFa.trim().lowercase(Locale.US)
                else -> DEFAULT_FLASH_ATTN
            }
            cfg.put("flashAttn", if (isValidFlashAttnMode(faNorm)) faNorm else DEFAULT_FLASH_ATTN)

            var mmap = cfg.optString("mmapMode", DEFAULT_MMAP_MODE).trim().lowercase(Locale.US)
            if (!isValidMmapMode(mmap)) mmap = DEFAULT_MMAP_MODE
            cfg.put("mmapMode", mmap)
            cfg.put("mlock", cfg.optBoolean("mlock", DEFAULT_MLOCK))
        } catch (_: Exception) {
        }
        return cfg
    }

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
                if (patch.has("liteRtBackend")) {
                    cfg.put("liteRtBackend", patch.optString("liteRtBackend", DEFAULT_LITERT_BACKEND))
                }
                if (patch.has("perfPreset")) cfg.put("perfPreset", patch.optString("perfPreset", DEFAULT_PERF_PRESET))
                if (patch.has("gpuLayers")) cfg.put("gpuLayers", patch.optInt("gpuLayers", cfg.optInt("gpuLayers", DEFAULT_GPU_LAYERS)))
                if (patch.has("threadsBatch")) cfg.put("threadsBatch", patch.optInt("threadsBatch", cfg.optInt("threadsBatch", DEFAULT_THREADS_BATCH)))
                if (patch.has("batchSize")) cfg.put("batchSize", patch.optInt("batchSize", cfg.optInt("batchSize", DEFAULT_BATCH_SIZE)))
                if (patch.has("ubatchSize")) cfg.put("ubatchSize", patch.optInt("ubatchSize", cfg.optInt("ubatchSize", DEFAULT_UBATCH_SIZE)))
                if (patch.has("flashAttn")) {
                    val rawFa = patch.opt("flashAttn")
                    cfg.put(
                        "flashAttn",
                        when (rawFa) {
                            is Boolean -> if (rawFa) "on" else "off"
                            is String -> rawFa
                            else -> cfg.optString("flashAttn", DEFAULT_FLASH_ATTN)
                        }
                    )
                }
                if (patch.has("cacheReuse")) cfg.put("cacheReuse", patch.optInt("cacheReuse", cfg.optInt("cacheReuse", DEFAULT_CACHE_REUSE)))
                if (patch.has("mmapMode")) cfg.put("mmapMode", patch.optString("mmapMode", DEFAULT_MMAP_MODE))
                if (patch.has("mlock")) cfg.put("mlock", patch.optBoolean("mlock", DEFAULT_MLOCK))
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
            out.put("liteRtBackend", cfg.optString("liteRtBackend", DEFAULT_LITERT_BACKEND))
            out.put("perfPreset", cfg.optString("perfPreset", DEFAULT_PERF_PRESET))
            out.put("gpuLayers", cfg.optInt("gpuLayers", DEFAULT_GPU_LAYERS))
            out.put("threadsBatch", cfg.optInt("threadsBatch", DEFAULT_THREADS_BATCH))
            out.put("batchSize", cfg.optInt("batchSize", DEFAULT_BATCH_SIZE))
            out.put("ubatchSize", cfg.optInt("ubatchSize", DEFAULT_UBATCH_SIZE))
            out.put("flashAttn", cfg.optString("flashAttn", DEFAULT_FLASH_ATTN))
            out.put("cacheReuse", cfg.optInt("cacheReuse", DEFAULT_CACHE_REUSE))
            out.put("mmapMode", cfg.optString("mmapMode", DEFAULT_MMAP_MODE))
            out.put("mlock", cfg.optBoolean("mlock", DEFAULT_MLOCK))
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
        return norm == "cpu" || norm == "vulkan" || norm == "opencl" || norm == "npu" || norm == "gpu"
    }

    @JvmStatic
    fun isValidLiteRtBackend(backend: String?): Boolean {
        val norm = backend?.trim()?.lowercase(Locale.US) ?: return false
        return norm == "npu" || norm == "gpu" || norm == "cpu"
    }

    @JvmStatic
    fun isValidPerfPreset(preset: String?): Boolean {
        val norm = preset?.trim()?.lowercase(Locale.US) ?: return false
        return norm == "auto" || norm == "fast" || norm == "balanced" || norm == "low_ram" || norm == "quality" || norm == "custom"
    }

    @JvmStatic
    fun isValidFlashAttnMode(mode: String?): Boolean {
        val norm = mode?.trim()?.lowercase(Locale.US) ?: return false
        return norm == "auto" || norm == "on" || norm == "off"
    }

    @JvmStatic
    fun isValidMmapMode(mode: String?): Boolean {
        val norm = mode?.trim()?.lowercase(Locale.US) ?: return false
        return norm == "auto" || norm == "mmap" || norm == "no_mmap"
    }

    @JvmStatic
    fun clampGpuLayers(layers: Int): Int {
        if (layers < -1) return -1
        if (layers > 99) return 99
        return layers
    }

    @JvmStatic
    fun clampBatchSize(size: Int): Int {
        if (size < 64) return 64
        if (size > 4096) return 4096
        return size
    }

    @JvmStatic
    fun clampUbatchSize(size: Int, batchSize: Int): Int {
        val safeBatch = clampBatchSize(batchSize)
        var n = size
        if (n < 32) n = 32
        if (n > 2048) n = 2048
        if (n > safeBatch) n = safeBatch
        return n
    }

    @JvmStatic
    fun clampCacheReuse(reuse: Int): Int {
        if (reuse < 0) return 0
        if (reuse > 4096) return 4096
        return reuse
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
            val f = resolveModelFile(filesDir, m) ?: continue
            if (f.isFile && f.length() > 0L) {
                try {
                    val copy = JSONObject(m.toString())
                    val fmt = LocalModelFormat.fromFilename(f.name) ?: resolveFormatForRecord(m)
                    val isLinked = isExternalLinkedRecord(m)
                    val source = m.optString("source", if (isLinked) SOURCE_LOCAL_STORAGE else SOURCE_HUGGINGFACE)
                    val targetHint = LocalModelFormat.parseArtifactTargetHint(
                        m.optString("filename", f.name),
                        fmt
                    )
                    copy.put("filePath", f.absolutePath)
                    copy.put("format", fmt.id)
                    copy.put("engine", fmt.engine)
                    copy.put("source", source)
                    copy.put("managedFile", !isLinked)
                    copy.put("targetLabel", targetHint.targetLabel)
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
        return findDownloadedModel(context.filesDir, modelId, readDeviceResources(context).totalRamMb)
    }

    @JvmStatic
    internal fun findDownloadedModel(filesDir: File, modelId: String?, totalRamMb: Long): JSONObject? {
        if (!isSafeModelId(modelId)) {
            return null
        }
        val cleanId = modelId!!.trim()
        val models = getDownloadedModels(filesDir, totalRamMb)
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

    /**
     * Registers an existing `.gguf`, `.litertlm`, or `.litert` model file already stored on
     * internal/shared storage (`/storage/emulated/0/...`) WITHOUT copying the multi-GB file.
     *
     * Records `source = "local_storage"` and `managedFile = false` so removing this model from
     * Paragrav NEVER deletes the user's file on disk.
     */
    @JvmStatic
    fun registerExternalModelFile(
        context: Context,
        filePath: String?,
        contentUri: String? = null,
        displayNameOverride: String? = null
    ): JSONObject {
        val appDataDir = try {
            context.applicationInfo?.dataDir?.let { File(it) }
        } catch (_: Throwable) {
            null
        }
        val allowedRoots = ArrayList<File>()
        try {
            Environment.getExternalStorageDirectory()?.let { allowedRoots.add(it) }
        } catch (_: Throwable) {
        }
        allowedRoots.add(File("/storage/emulated/0"))
        allowedRoots.add(File("/sdcard"))
        try {
            context.getExternalFilesDir(null)?.let { allowedRoots.add(it) }
        } catch (_: Throwable) {
        }
        val res = readDeviceResources(context)
        return registerExternalModelFileInternal(
            filesDir = context.filesDir,
            appDataDir = appDataDir,
            allowedExternalRoots = allowedRoots,
            totalRamMb = res.totalRamMb,
            filePath = filePath,
            contentUri = contentUri,
            displayNameOverride = displayNameOverride
        )
    }

    @JvmStatic
    internal fun registerExternalModelFileInternal(
        filesDir: File,
        appDataDir: File?,
        allowedExternalRoots: List<File>,
        totalRamMb: Long,
        filePath: String?,
        contentUri: String? = null,
        displayNameOverride: String? = null
    ): JSONObject {
        val out = JSONObject()
        try {
            val rawPath = filePath?.trim().orEmpty()
            if (rawPath.isEmpty()) {
                return out.put("ok", false).put("error", "Model file path is empty.")
            }
            val rawFile = File(rawPath)
            if (!rawFile.exists() || !rawFile.isFile) {
                return out.put("ok", false).put("error", "Model file not found: $rawPath")
            }
            val canonFile = rawFile.canonicalFile
            if (!canonFile.canRead() || canonFile.length() <= 0L) {
                return out.put("ok", false).put("error", "Cannot read model file (check storage permissions): ${canonFile.name}")
            }

            if (AppFileProvider.isSensitivePath(canonFile.path, filesDir, appDataDir)) {
                return out.put("ok", false).put("error", "Refused to open app-private sensitive file.")
            }
            val insideAllowed = allowedExternalRoots.any { root ->
                try {
                    PathSafety.isInside(root.canonicalFile, canonFile)
                } catch (_: Throwable) {
                    false
                }
            }
            if (!insideAllowed) {
                return out.put("ok", false).put(
                    "error",
                    "Selected model must reside in internal/shared storage (e.g. /storage/emulated/0/...)."
                )
            }

            val fmt = LocalModelFormat.fromFilename(canonFile.name)
                ?: return out.put("ok", false).put(
                    "error",
                    "Unsupported file type '${canonFile.name}'. Supported formats: .litertlm, .litert, .gguf."
                )

            if (!LocalModelFormat.isValidModelHeader(canonFile, fmt)) {
                return out.put("ok", false).put(
                    "error",
                    "File '${canonFile.name}' failed ${fmt.displayLabel} header validation (corrupted or mismatched format)."
                )
            }

            val modelId = makeExternalModelId(canonFile.path, canonFile.name)
            val baseDisplay = displayNameOverride?.trim().orEmpty().ifEmpty {
                LocalModelFormat.stripExtension(canonFile.name)
            }
            val targetHint = LocalModelFormat.parseArtifactTargetHint(canonFile.name, fmt)

            val record = JSONObject().apply {
                put("id", modelId)
                put("repoId", "local-storage")
                put("filename", canonFile.name)
                put("displayName", baseDisplay)
                put("filePath", canonFile.path)
                put("externalPath", canonFile.path)
                put("contentUri", contentUri?.trim().orEmpty())
                put("source", SOURCE_LOCAL_STORAGE)
                put("managedFile", false)
                put("format", fmt.id)
                put("engine", fmt.engine)
                put("targetLabel", targetHint.targetLabel)
                put("sizeBytes", canonFile.length())
                put("sizeMb", maxOf(1L, (canonFile.length() + MB - 1) / MB))
                put("quantization", HuggingFaceCatalog.extractQuantizationTag(canonFile.name))
                put("supportsThinking", HuggingFaceCatalog.inferThinkingSupport(baseDisplay, canonFile.name))
                put("supportsImages", HuggingFaceCatalog.inferVisionSupport(baseDisplay, canonFile.name))
                put("importedAt", System.currentTimeMillis())
            }

            upsertDownloadedModel(filesDir, record, totalRamMb)

            out.put("ok", true)
            out.put("linkedZeroCopy", true)
            out.put("modelId", modelId)
            out.put("model", record)
            return out
        } catch (e: Exception) {
            return out.put("ok", false).put("error", e.message ?: "Failed to register local model")
        }
    }

    /**
     * Imports a user-picked SAF content URI (`.litertlm`, `.litert`, `.gguf`):
     * - First attempts zero-copy direct path resolution into `/storage/emulated/0/...` so
     *   multi-GB models are never duplicated unnecessarily.
     * - Only falls back to streaming a managed copy into `local_models/` when the SAF provider
     *   does not expose a directly readable filesystem path.
     */
    @JvmStatic
    fun importModelFromContentUri(
        context: Context,
        uri: Uri,
        listener: DownloadListener? = null
    ): JSONObject {
        val displayName = DocumentsContractHelper.queryDisplayName(context, uri)
        val resolvedPath = DocumentsContractHelper.resolveDocumentUriToPath(context, uri)

        if (!resolvedPath.isNullOrBlank()) {
            val f = File(resolvedPath)
            if (f.isFile && f.canRead() && LocalModelFormat.fromFilename(f.name) != null) {
                val linked = registerExternalModelFile(
                    context = context,
                    filePath = resolvedPath,
                    contentUri = uri.toString(),
                    displayNameOverride = LocalModelFormat.stripExtension(
                        if (displayName.isNotBlank()) displayName else f.name
                    )
                )
                if (linked.optBoolean("ok", false)) {
                    val rec = linked.optJSONObject("model")
                    if (rec != null) {
                        listener?.onComplete(linked.optString("modelId", ""), rec)
                    }
                    return linked
                }
            }
        }

        val effectiveFilename = if (displayName.isNotBlank()) displayName else "imported-model"
        val fmt = LocalModelFormat.fromFilename(effectiveFilename)
        if (fmt == null) {
            val err = "Unsupported file '$effectiveFilename'. Select a .litertlm, .litert, or .gguf model."
            listener?.onError("", err, false)
            return JSONObject().put("ok", false).put("error", err)
        }

        val modelId = makeExternalModelId(uri.toString(), effectiveFilename)
        val targetFile = getModelFile(context, modelId, fmt)
        val partFile = File(targetFile.absolutePath + ".part")
        try {
            val input = context.contentResolver.openInputStream(uri)
                ?: throw IOException("Unable to open selected file stream.")
            var copied = 0L
            val startMs = System.currentTimeMillis()
            var lastEmitMs = 0L
            input.use { stream ->
                FileOutputStream(partFile).use { fos ->
                    val buf = ByteArray(128 * 1024)
                    while (true) {
                        val n = stream.read(buf)
                        if (n == -1) break
                        fos.write(buf, 0, n)
                        copied += n
                        val now = System.currentTimeMillis()
                        if (listener != null && now - lastEmitMs >= PROGRESS_THROTTLE_MS) {
                            val elapsedSec = maxOf(0.001, (now - startMs) / 1000.0)
                            listener.onProgress(modelId, copied, -1L, copied / elapsedSec)
                            lastEmitMs = now
                        }
                    }
                    fos.flush()
                }
            }
            if (!LocalModelFormat.isValidModelHeader(partFile, fmt)) {
                partFile.delete()
                val err = "Imported file '$effectiveFilename' is not a valid ${fmt.displayLabel} binary."
                listener?.onError(modelId, err, false)
                return JSONObject().put("ok", false).put("error", err)
            }
            moveAtomically(partFile, targetFile)

            val baseDisplay = LocalModelFormat.stripExtension(effectiveFilename)
            val targetHint = LocalModelFormat.parseArtifactTargetHint(effectiveFilename, fmt)
            val record = JSONObject().apply {
                put("id", modelId)
                put("repoId", "imported")
                put("filename", effectiveFilename)
                put("displayName", baseDisplay)
                put("filePath", targetFile.absolutePath)
                put("contentUri", uri.toString())
                put("source", SOURCE_IMPORTED_COPY)
                put("managedFile", true)
                put("format", fmt.id)
                put("engine", fmt.engine)
                put("targetLabel", targetHint.targetLabel)
                put("sizeBytes", targetFile.length())
                put("sizeMb", maxOf(1L, (targetFile.length() + MB - 1) / MB))
                put("quantization", HuggingFaceCatalog.extractQuantizationTag(effectiveFilename))
                put("supportsThinking", HuggingFaceCatalog.inferThinkingSupport(baseDisplay, effectiveFilename))
                put("supportsImages", HuggingFaceCatalog.inferVisionSupport(baseDisplay, effectiveFilename))
                put("importedAt", System.currentTimeMillis())
            }
            upsertDownloadedModel(context, record)
            listener?.onComplete(modelId, record)
            return JSONObject().apply {
                put("ok", true)
                put("linkedZeroCopy", false)
                put("modelId", modelId)
                put("model", record)
            }
        } catch (e: Exception) {
            partFile.delete()
            val err = e.message ?: "Failed to import model file"
            listener?.onError(modelId, err, false)
            return JSONObject().put("ok", false).put("error", err)
        }
    }

    /**
     * Scans common internal-storage directories (`/storage/emulated/0/Download`, `Documents`,
     * `Models`, `LLM`, `AI`, etc.) up to bounded depth for existing `.litertlm`, `.litert`,
     * and `.gguf` files so users can one-tap open/link models already on their device.
     */
    @JvmStatic
    fun scanExternalStorageForModels(context: Context): JSONObject {
        val baseDir = try {
            Environment.getExternalStorageDirectory()
        } catch (_: Throwable) {
            File("/storage/emulated/0")
        }
        val dev = readDeviceResources(context)
        val registeredPaths = collectRegisteredCanonicalPaths(context.filesDir, dev.totalRamMb)
        return scanExternalStorageForModelsInternal(
            baseStorageDir = baseDir,
            registeredCanonicalPaths = registeredPaths,
            totalRamMb = dev.totalRamMb,
            availRamMb = dev.availRamMb,
            freeStorageMb = dev.freeStorageMb
        )
    }

    private fun collectRegisteredCanonicalPaths(filesDir: File, totalRamMb: Long): Set<String> {
        val out = HashSet<String>()
        val arr = getDownloadedModels(filesDir, totalRamMb)
        for (i in 0 until arr.length()) {
            val m = arr.optJSONObject(i) ?: continue
            val p = m.optString("externalPath", "").trim()
                .ifEmpty { m.optString("filePath", "").trim() }
            if (p.isNotEmpty()) {
                try {
                    out.add(File(p).canonicalPath)
                } catch (_: Throwable) {
                    out.add(p)
                }
            }
        }
        return out
    }

    @JvmStatic
    internal fun scanExternalStorageForModelsInternal(
        baseStorageDir: File?,
        registeredCanonicalPaths: Set<String>,
        totalRamMb: Long,
        availRamMb: Long,
        freeStorageMb: Long,
        maxDepth: Int = 3,
        maxResults: Int = 60
    ): JSONObject {
        val result = JSONObject()
        val found = ArrayList<JSONObject>()
        val seen = HashSet<String>()
        if (baseStorageDir == null || !baseStorageDir.isDirectory) {
            return result.put("ok", true).put("files", JSONArray()).put("scannedRoot", "")
        }

        val candidateDirs = listOf(
            File(baseStorageDir, "Download"),
            File(baseStorageDir, "Downloads"),
            File(baseStorageDir, "Documents"),
            File(baseStorageDir, "Models"),
            File(baseStorageDir, "models"),
            File(baseStorageDir, "LLM"),
            File(baseStorageDir, "AI"),
            File(baseStorageDir, "LiteRT"),
            File(baseStorageDir, "GGUF")
        )

        fun scanDir(dir: File, depth: Int) {
            if (depth > maxDepth || found.size >= maxResults || !dir.isDirectory || !dir.canRead()) return
            val nameLower = dir.name.lowercase(Locale.US)
            if (depth > 0 && (nameLower.startsWith(".") || nameLower == "android" || nameLower == "dcim" ||
                    nameLower == "pictures" || nameLower == "movies" || nameLower == "music" ||
                    nameLower == "node_modules" || nameLower == ".git")
            ) {
                return
            }
            val children = try {
                dir.listFiles()
            } catch (_: Throwable) {
                null
            } ?: return

            for (child in children) {
                if (found.size >= maxResults) return
                if (child.isDirectory) {
                    scanDir(child, depth + 1)
                } else if (child.isFile && child.length() > 1024L && child.canRead()) {
                    val fmt = LocalModelFormat.fromFilename(child.name) ?: continue
                    val canonPath = try {
                        child.canonicalPath
                    } catch (_: Throwable) {
                        child.absolutePath
                    }
                    if (!seen.add(canonPath)) continue
                    if (!LocalModelFormat.isValidModelHeader(child, fmt)) continue
                    val targetHint = LocalModelFormat.parseArtifactTargetHint(child.name, fmt)
                    val item = JSONObject().apply {
                        put("path", canonPath)
                        put("filename", child.name)
                        put("displayName", LocalModelFormat.stripExtension(child.name))
                        put("parentDir", child.parentFile?.name ?: "")
                        put("format", fmt.id)
                        put("engine", fmt.engine)
                        put("targetLabel", targetHint.targetLabel)
                        put("quantization", HuggingFaceCatalog.extractQuantizationTag(child.name))
                        put("sizeBytes", child.length())
                        put("sizeMb", maxOf(1L, (child.length() + MB - 1) / MB))
                        put("alreadyAdded", registeredCanonicalPaths.contains(canonPath))
                        put(
                            "compatibility",
                            HuggingFaceCatalog.computeCompatibility(
                                child.length(), totalRamMb, availRamMb, freeStorageMb
                            )
                        )
                    }
                    found.add(item)
                }
            }
        }

        // Check top-level files directly under /storage/emulated/0 (depth 0 only)
        try {
            baseStorageDir.listFiles()?.forEach { child ->
                if (found.size < maxResults && child.isFile && child.length() > 1024L && child.canRead()) {
                    val fmt = LocalModelFormat.fromFilename(child.name) ?: return@forEach
                    val canonPath = try { child.canonicalPath } catch (_: Throwable) { child.absolutePath }
                    if (seen.add(canonPath) && LocalModelFormat.isValidModelHeader(child, fmt)) {
                        val targetHint = LocalModelFormat.parseArtifactTargetHint(child.name, fmt)
                        found.add(JSONObject().apply {
                            put("path", canonPath)
                            put("filename", child.name)
                            put("displayName", LocalModelFormat.stripExtension(child.name))
                            put("parentDir", baseStorageDir.name)
                            put("format", fmt.id)
                            put("engine", fmt.engine)
                            put("targetLabel", targetHint.targetLabel)
                            put("quantization", HuggingFaceCatalog.extractQuantizationTag(child.name))
                            put("sizeBytes", child.length())
                            put("sizeMb", maxOf(1L, (child.length() + MB - 1) / MB))
                            put("alreadyAdded", registeredCanonicalPaths.contains(canonPath))
                            put(
                                "compatibility",
                                HuggingFaceCatalog.computeCompatibility(
                                    child.length(), totalRamMb, availRamMb, freeStorageMb
                                )
                            )
                        })
                    }
                }
            }
        } catch (_: Throwable) {
        }

        for (sub in candidateDirs) {
            if (sub.isDirectory) {
                scanDir(sub, 0)
            }
        }

        found.sortWith(Comparator { a, b ->
            val aLite = a.optString("format") != "gguf"
            val bLite = b.optString("format") != "gguf"
            if (aLite != bLite) if (aLite) -1 else 1
            else a.optString("filename").compareTo(b.optString("filename"), ignoreCase = true)
        })

        val arr = JSONArray()
        for (item in found) arr.put(item)
        result.put("ok", true)
        result.put("scannedRoot", baseStorageDir.absolutePath)
        result.put("files", arr)
        return result
    }

    @JvmStatic
    fun deleteModel(context: Context, modelId: String?): Boolean {
        val res = readDeviceResources(context)
        return deleteModelDetailed(context.filesDir, modelId, res.totalRamMb).ok
    }

    @JvmStatic
    fun deleteModelDetailed(context: Context, modelId: String?): DeleteModelResult {
        val res = readDeviceResources(context)
        return deleteModelDetailed(context.filesDir, modelId, res.totalRamMb)
    }

    @JvmStatic
    internal fun deleteModel(filesDir: File, modelId: String?, totalRamMb: Long): Boolean {
        return deleteModelDetailed(filesDir, modelId, totalRamMb).ok
    }

    /**
     * CRITICAL SAFETY:
     * - For externally linked models (`source == "local_storage"` or `managedFile == false`),
     *   ONLY removes the registry entry and any temporary `.litert` symlink under `litert_runtime/links/`.
     *   NEVER deletes the user's original file in `/storage/emulated/0/...`!
     * - For app-managed files (`source == "huggingface"` or `source == "imported_copy"`),
     *   ONLY deletes files whose canonical path is strictly inside `getModelsDir(filesDir)` and not a symlink.
     */
    @JvmStatic
    internal fun deleteModelDetailed(filesDir: File, modelId: String?, totalRamMb: Long): DeleteModelResult {
        if (!isSafeModelId(modelId)) {
            return DeleteModelResult(false, false, false, false)
        }
        val cleanId = modelId!!.trim()
        cancelDownload(cleanId)

        var existingRecord: JSONObject? = null
        var removed = false
        synchronized(CONFIG_LOCK) {
            val cfg = loadConfig(filesDir, totalRamMb)
            val oldArr = cfg.optJSONArray("models")
            val newArr = JSONArray()
            var nextActive = ""
            if (oldArr != null) {
                for (i in 0 until oldArr.length()) {
                    val m = oldArr.optJSONObject(i) ?: continue
                    val mid = m.optString("id", "")
                    if (cleanId == mid) {
                        existingRecord = m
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
        }

        // Clean up any tiny .litert symlink under litert_runtime/links (never deletes symlink target)
        cleanupLiteRtSymlinks(filesDir, cleanId)

        val rec = existingRecord
        if (rec != null && isExternalLinkedRecord(rec)) {
            val extPath = rec.optString("externalPath", "").trim()
                .ifEmpty { rec.optString("filePath", "").trim() }
            return DeleteModelResult(
                ok = removed,
                removedFromRegistry = removed,
                deletedManagedFile = false,
                preservedExternalFile = true,
                externalPath = extPath
            )
        }

        val modelsDirCanon = try {
            getModelsDir(filesDir).canonicalFile
        } catch (_: IOException) {
            getModelsDir(filesDir)
        }
        var deletedAny = false
        for (fmt in LocalModelFormat.values()) {
            val modelFile = getModelFile(filesDir, cleanId, fmt)
            val partFile = File(modelFile.absolutePath + ".part")
            val etagFile = File(modelFile.absolutePath + ".etag")
            if (safeDeleteManagedChild(modelsDirCanon, modelFile)) {
                deletedAny = true
            }
            if (safeDeleteManagedChild(modelsDirCanon, partFile)) {
                deletedAny = true
            }
            safeDeleteManagedChild(modelsDirCanon, etagFile)
        }

        return DeleteModelResult(
            ok = deletedAny || removed,
            removedFromRegistry = removed,
            deletedManagedFile = deletedAny,
            preservedExternalFile = false
        )
    }

    private fun safeDeleteManagedChild(modelsDirCanon: File, candidate: File): Boolean {
        if (!candidate.exists()) return false
        if (isSymbolicLink(candidate)) return false
        return try {
            if (!PathSafety.isInside(modelsDirCanon, candidate.canonicalFile)) {
                false
            } else {
                candidate.delete()
            }
        } catch (_: Throwable) {
            false
        }
    }

    private fun cleanupLiteRtSymlinks(filesDir: File, modelId: String) {
        val linkDir = File(LiteRtLmRuntimeStore.getRuntimeDir(filesDir), "links")
        if (!linkDir.isDirectory) return
        val safeId = modelId.replace(Regex("[^A-Za-z0-9._-]"), "_")
        for (ext in arrayOf(".litertlm", ".task")) {
            val link = File(linkDir, "$safeId$ext")
            try {
                if (isSymbolicLink(link)) {
                    link.delete()
                }
            } catch (_: Throwable) {
            }
        }
    }

    private fun isSymbolicLink(f: File): Boolean {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.LOLLIPOP) {
            try {
                val st = Os.lstat(f.path)
                if (st != null) return OsConstants.S_ISLNK(st.st_mode)
            } catch (_: Throwable) {
            }
        }
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            return try {
                NioApi26.isSymbolicLink(f)
            } catch (_: Throwable) {
                false
            }
        }
        if (Build.VERSION.SDK_INT == 0) {
            return JvmNio.isSymbolicLink(f)
        }
        return false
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
        val cleanId = modelId.trim()
        val flag = ACTIVE_CANCEL_FLAGS[cleanId]
        val connRef = ACTIVE_CONNECTIONS[cleanId]
        if (flag != null) {
            flag.set(true)
            val conn = connRef?.getAndSet(null)
            if (conn != null) {
                val isMain = try {
                    Looper.myLooper() != null && Looper.myLooper() == Looper.getMainLooper()
                } catch (_: Throwable) {
                    false
                }
                if (isMain) {
                    Thread({
                        try {
                            conn.disconnect()
                        } catch (_: Throwable) {
                        }
                    }, "AgyHfCancelDisc").apply {
                        isDaemon = true
                        start()
                    }
                } else {
                    try {
                        conn.disconnect()
                    } catch (_: Throwable) {
                    }
                }
            }
            return true
        }
        return false
    }

    @JvmStatic
    fun downloadModelAsync(context: Context, spec: JSONObject?, listener: DownloadListener?) {
        val repoId = spec?.optString("repoId", "")?.trim() ?: ""
        val filename = spec?.optString("filename", "")?.trim() ?: ""
        val fmt = LocalModelFormat.fromFilename(filename)
        if (fmt == null) {
            listener?.onError("", "Unsupported model file format: $filename", false)
            return
        }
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
        val connRef = AtomicReference<HttpURLConnection?>(null)
        ACTIVE_CONNECTIONS[modelId] = connRef

        val hfToken = getHfToken(context)
        val targetFile = getModelFile(context, modelId, fmt)
        val downloadUrl = HuggingFaceCatalog.buildDownloadUrl(repoId, filename)

        DOWNLOAD_EXECUTOR.execute {
            val targetModelId = modelId
            try {
                val totalBytes = downloadToFile(
                    downloadUrl,
                    targetFile,
                    hfToken,
                    cancelFlag,
                    RedirectValidator { url -> HuggingFaceCatalog.isAllowedDownloadRedirectUrl(url) },
                    object : DownloadListener {
                        override fun onProgress(
                            modelId: String,
                            downloadedBytes: Long,
                            totalBytes: Long,
                            bytesPerSec: Double
                        ) {
                            val p = JSONObject()
                            try {
                                p.put("modelId", targetModelId)
                                p.put("repoId", repoId)
                                p.put("filename", filename)
                                p.put("format", fmt.id)
                                p.put("downloadedBytes", downloadedBytes)
                                p.put("totalBytes", totalBytes)
                                p.put("bytesPerSec", bytesPerSec)
                            } catch (_: Exception) {
                            }
                            ACTIVE_PROGRESS[targetModelId] = p
                            listener?.onProgress(targetModelId, downloadedBytes, totalBytes, bytesPerSec)
                        }

                        override fun onComplete(modelId: String, modelRecord: JSONObject) {}
                        override fun onError(modelId: String, error: String?, cancelled: Boolean) {}
                    },
                    fmt,
                    connRef
                )

                val targetHint = LocalModelFormat.parseArtifactTargetHint(filename, fmt)
                val record = JSONObject()
                record.put("id", modelId)
                record.put("repoId", repoId)
                record.put("filename", filename)
                var displayName = spec?.optString("displayName", "")?.trim() ?: ""
                if (displayName.isEmpty()) {
                    val curated = HuggingFaceCatalog.findCuratedByRepo(repoId)
                    displayName = curated?.displayName ?: LocalModelFormat.stripExtension(filename.substringAfterLast('/'))
                }
                record.put("displayName", displayName)
                record.put("filePath", targetFile.absolutePath)
                record.put("source", SOURCE_HUGGINGFACE)
                record.put("managedFile", true)
                record.put("format", fmt.id)
                record.put("engine", fmt.engine)
                record.put("targetLabel", targetHint.targetLabel)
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

                // Re-check cancelFlag inside CONFIG_LOCK so a concurrent deleteModelDetailed()
                // cannot race and have the deleted model resurrected into config/disk.
                val res = readDeviceResources(context)
                synchronized(CONFIG_LOCK) {
                    if (cancelFlag.get()) {
                        try {
                            val modelsDirCanon = getModelsDir(context.filesDir).canonicalFile
                            safeDeleteManagedChild(modelsDirCanon, targetFile)
                            safeDeleteManagedChild(modelsDirCanon, File(targetFile.absolutePath + ".part"))
                            safeDeleteManagedChild(modelsDirCanon, File(targetFile.absolutePath + ".etag"))
                        } catch (_: Throwable) {
                        }
                        throw DownloadCancelledException()
                    }
                    upsertDownloadedModel(context.filesDir, record, res.totalRamMb)
                }
                listener?.onComplete(modelId, record)
            } catch (_: DownloadCancelledException) {
                listener?.onError(modelId, "Download cancelled", true)
            } catch (e: Exception) {
                if (cancelFlag.get()) {
                    listener?.onError(modelId, "Download cancelled", true)
                } else {
                    listener?.onError(modelId, redactSecret(e.message, hfToken, "Download failed"), false)
                }
            } finally {
                ACTIVE_PROGRESS.remove(modelId)
                ACTIVE_CONNECTIONS.remove(modelId, connRef)
                ACTIVE_CANCEL_FLAGS.remove(modelId, cancelFlag)
            }
        }
    }

    internal class DownloadCancelledException : IOException("Download cancelled")

    private fun parseContentRangeStart(header: String?): Long? {
        if (header.isNullOrBlank()) return null
        val trimmed = header.trim()
        if (!trimmed.regionMatches(0, "bytes ", 0, 6, ignoreCase = true)) return null
        val rangePart = trimmed.substring(6).trim().substringBefore('/')
        val dash = rangePart.indexOf('-')
        if (dash <= 0) return null
        return rangePart.substring(0, dash).trim().toLongOrNull()
    }

    private fun parseContentRangeTotal(header: String?): Long? {
        if (header.isNullOrBlank()) return null
        val trimmed = header.trim()
        if (!trimmed.regionMatches(0, "bytes ", 0, 6, ignoreCase = true)) return null
        val slash = trimmed.indexOf('/')
        if (slash < 0 || slash + 1 >= trimmed.length) return null
        val totalStr = trimmed.substring(slash + 1).trim()
        if (totalStr == "*") return null
        return totalStr.toLongOrNull()
    }

    private fun normalizeStrongEtag(rawEtag: String?): String? {
        val v = rawEtag?.trim().orEmpty()
        return if (v.isNotEmpty() && !v.startsWith("W/", ignoreCase = true) && isSafeHeaderValue(v)) v else null
    }

    private fun readStrongEtag(etagFile: File): String? {
        if (!etagFile.isFile || etagFile.length() <= 0L || etagFile.length() > 512L) return null
        return try {
            val v = FileInputStream(etagFile).use { String(it.readBytes(), StandardCharsets.UTF_8) }
            normalizeStrongEtag(v)
        } catch (_: Exception) {
            null
        }
    }

    private fun writeStrongEtag(etagFile: File, rawEtag: String?) {
        val v = normalizeStrongEtag(rawEtag) ?: return
        try {
            FileOutputStream(etagFile, false).use { it.write(v.toByteArray(StandardCharsets.UTF_8)) }
        } catch (_: Exception) {
        }
    }

    /**
     * Resumable download into `targetFile + ".part"` with manual redirect allowlisting,
     * Authorization header stripping on cross-host redirects, ETag/`If-Range` & `Content-Range`
     * verification, exact Content-Length EOF check, format-aware binary magic verification
     * (GGUF / LITERTLM / LITERT), and atomic rename.
     */
    @JvmStatic
    @JvmOverloads
    @Throws(IOException::class)
    internal fun downloadToFile(
        initialUrl: String,
        targetFile: File,
        hfToken: String?,
        cancelFlag: AtomicBoolean?,
        validator: RedirectValidator?,
        progressListener: DownloadListener?,
        format: LocalModelFormat = LocalModelFormat.fromFilename(targetFile.name) ?: LocalModelFormat.GGUF,
        activeConnRef: AtomicReference<HttpURLConnection?>? = null
    ): Long {
        val parent = targetFile.parentFile
        if (parent != null && !parent.exists()) {
            parent.mkdirs()
        }
        val partFile = File(targetFile.absolutePath + ".part")
        val etagFile = File(targetFile.absolutePath + ".etag")
        var offset = if (partFile.isFile) partFile.length() else 0L

        val initialHost = extractHostLower(initialUrl)
        val cleanToken = hfToken?.trim() ?: ""

        for (resumeAttempt in 0..1) {
            var currentUrl = initialUrl
            var sendAuth = cleanToken.isNotEmpty() && isSafeHeaderValue(cleanToken)
            val savedEtag = if (offset > 0L) readStrongEtag(etagFile) else null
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
                    activeConnRef?.set(conn)
                    if (cancelFlag != null && cancelFlag.get()) {
                        activeConnRef?.compareAndSet(conn, null)
                        conn.disconnect()
                        conn = null
                        throw DownloadCancelledException()
                    }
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
                        if (savedEtag != null) {
                            conn.setRequestProperty("If-Range", savedEtag)
                        }
                    }

                    responseCode = conn.responseCode
                    if (responseCode == 301 || responseCode == 302 || responseCode == 303 ||
                        responseCode == 307 || responseCode == 308
                    ) {
                        val location = conn.getHeaderField("Location")
                        activeConnRef?.compareAndSet(conn, null)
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
                    val activeConn416 = conn
                    val totalFromRange = parseContentRangeTotal(activeConn416?.getHeaderField("Content-Range"))
                    if (cancelFlag != null && cancelFlag.get()) {
                        partFile.delete()
                        etagFile.delete()
                        throw DownloadCancelledException()
                    }
                    if (totalFromRange != null && totalFromRange == offset && isValidModelHeader(partFile, format)) {
                        moveAtomically(partFile, targetFile)
                        etagFile.delete()
                        return targetFile.length()
                    } else {
                        partFile.delete()
                        etagFile.delete()
                        if (resumeAttempt == 0) {
                            offset = 0L
                            continue
                        }
                        throw IOException("Existing partial file did not match remote size and was removed. Please retry download.")
                    }
                }
                if (responseCode != 200 && responseCode != 206) {
                    throw IOException("Download failed with HTTP $responseCode")
                }

                val activeConn = conn ?: throw IOException("Download connection unavailable.")
                var append = responseCode == 206 && offset > 0L
                if (append) {
                    val contentRangeHeader = activeConn.getHeaderField("Content-Range")
                    if (!contentRangeHeader.isNullOrBlank()) {
                        val rangeStart = parseContentRangeStart(contentRangeHeader)
                        if (rangeStart == null || rangeStart != offset) {
                            // Upstream returned mismatched Content-Range; restart cleanly from 0 instead of splicing corrupt bytes.
                            partFile.delete()
                            etagFile.delete()
                            if (resumeAttempt == 0) {
                                offset = 0L
                                continue
                            }
                            throw IOException("Server returned invalid Content-Range for resumed download.")
                        }
                    }
                } else {
                    offset = 0L
                    append = false
                }
                val respEtag = activeConn.getHeaderField("ETag")
                val strongRespEtag = normalizeStrongEtag(respEtag)
                if (append && savedEtag != null && strongRespEtag != null && strongRespEtag != savedEtag) {
                    // Server ignored If-Range and returned 206 for a changed blob; restart cleanly from 0.
                    partFile.delete()
                    etagFile.delete()
                    if (resumeAttempt == 0) {
                        offset = 0L
                        continue
                    }
                    throw IOException("Server returned mismatched ETag while resuming download.")
                }
                if (!append) {
                    etagFile.delete()
                }
                writeStrongEtag(etagFile, respEtag)

                val contentLength = getContentLengthLongSafe(activeConn)
                val totalBytes = if (contentLength > 0L) offset + contentLength else -1L

                val input: InputStream = activeConn.inputStream
                val fos = FileOutputStream(partFile, append)
                var bytesSinceStart = 0L
                try {
                    val buffer = ByteArray(64 * 1024)
                    var downloaded = offset
                    val startMs = System.currentTimeMillis()
                    var lastEmitMs = 0L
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

                if (cancelFlag != null && cancelFlag.get()) {
                    partFile.delete()
                    etagFile.delete()
                    throw DownloadCancelledException()
                }
                if (contentLength > 0L && bytesSinceStart != contentLength) {
                    // Keep partFile + etagFile intact so user can seamlessly resume.
                    throw IOException(
                        "Download truncated ($bytesSinceStart of $contentLength bytes received). Please retry to resume."
                    )
                }
                if (!isValidModelHeader(partFile, format)) {
                    partFile.delete()
                    etagFile.delete()
                    throw IOException("Downloaded file is not a valid ${format.displayLabel} binary (bad magic header).")
                }
                if (cancelFlag != null && cancelFlag.get()) {
                    partFile.delete()
                    etagFile.delete()
                    throw DownloadCancelledException()
                }

                moveAtomically(partFile, targetFile)
                etagFile.delete()
                return targetFile.length()
            } finally {
                if (conn != null) {
                    activeConnRef?.compareAndSet(conn, null)
                    conn.disconnect()
                }
            }
        }
        throw IOException("Download failed after resume reset.")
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

    @TargetApi(Build.VERSION_CODES.O)
    private object NioApi26 {
        fun isSymbolicLink(f: File): Boolean = Files.isSymbolicLink(f.toPath())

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

    /** JVM unit-test fallback: Android stubs report SDK_INT 0, where NIO is present. */
    private object JvmNio {
        fun isSymbolicLink(f: File): Boolean {
            return try {
                val path = File::class.java.getMethod("toPath").invoke(f)
                Class.forName("java.nio.file.Files")
                    .getMethod("isSymbolicLink", Class.forName("java.nio.file.Path"))
                    .invoke(null, path) as Boolean
            } catch (_: Throwable) {
                false
            }
        }

        fun tryAtomicMove(src: File, dest: File): Boolean {
            return try {
                val pathClass = Class.forName("java.nio.file.Path")
                val copyOptionClass = Class.forName("java.nio.file.CopyOption")
                val std = Class.forName("java.nio.file.StandardCopyOption")
                val replace = std.getField("REPLACE_EXISTING").get(null)
                val atomic = std.getField("ATOMIC_MOVE").get(null)
                val options = java.lang.reflect.Array.newInstance(copyOptionClass, 2)
                java.lang.reflect.Array.set(options, 0, replace)
                java.lang.reflect.Array.set(options, 1, atomic)
                val srcPath = File::class.java.getMethod("toPath").invoke(src)
                val destPath = File::class.java.getMethod("toPath").invoke(dest)
                Class.forName("java.nio.file.Files")
                    .getMethod("move", pathClass, pathClass, Class.forName("[Ljava.nio.file.CopyOption;"))
                    .invoke(null, srcPath, destPath, options)
                true
            } catch (_: Throwable) {
                false
            }
        }
    }

    @Throws(IOException::class)
    private fun moveAtomically(src: File, dest: File) {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.LOLLIPOP) {
            try {
                Os.rename(src.absolutePath, dest.absolutePath)
                if (dest.exists() && !src.exists()) {
                    return
                }
            } catch (_: Throwable) {
            }
        }
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O && NioApi26.tryAtomicMove(src, dest)) {
            return
        }
        if (Build.VERSION.SDK_INT == 0 && JvmNio.tryAtomicMove(src, dest)) {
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

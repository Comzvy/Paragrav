package com.paragrav.ai.local

import android.content.ComponentCallbacks2
import android.content.Context
import android.os.Build
import android.util.Log
import com.paragrav.ai.AiModelManager
import com.paragrav.ai.AiProfileStore
import com.paragrav.ai.CloudCodeHybridProxy
import com.paragrav.core.CoreServerService
import org.json.JSONArray
import org.json.JSONObject
import java.io.BufferedReader
import java.io.ByteArrayOutputStream
import java.io.File
import java.io.FileOutputStream
import java.io.IOException
import java.io.InputStream
import java.io.InputStreamReader
import java.io.RandomAccessFile
import java.net.HttpURLConnection
import java.net.URL
import java.nio.charset.StandardCharsets
import java.util.ArrayList
import java.util.Locale
import java.util.concurrent.LinkedBlockingQueue
import java.util.concurrent.ThreadFactory
import java.util.concurrent.ThreadPoolExecutor
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicInteger

/**
 * Supervises dual local inference backends:
 * - `llama-server` (`$PREFIX/bin/llama-server`) for `.gguf` models
 * - Official Google AI Edge LiteRT-LM (`LiteRtLmEngineHost` + loopback `LiteRtLmHttpServer`)
 *   for `.litertlm` / `.litert` models with NPU (Google Tensor / Qualcomm Hexagon / MediaTek APU)
 *   -> GPU -> CPU automatic fallback
 *
 * Handles runtime installation, health/props probing, idle auto-unload, memory pressure shedding,
 * and synchronization of the `local-huggingface` profile in [AiModelManager].
 */
object LocalLlmManager {

    private const val TAG = "LocalLlmManager"
    private const val MB = 1024L * 1024L
    private const val MAX_LOG_BYTES = 2L * 1024L * 1024L
    private const val RECENT_LOG_TAIL_BYTES = 16 * 1024
    private const val MAX_PROPS_RESPONSE_BYTES = 256 * 1024
    private const val IDLE_CHECK_INTERVAL_MS = 30_000L
    private const val DEFAULT_START_TIMEOUT_MS = 90_000
    private const val PROBE_HEALTH_STARTUP_READ_TIMEOUT_MS = 1_500
    private const val PROBE_HEALTH_EXISTING_READ_TIMEOUT_MS = 4_000
    private const val INSTALL_LOG_THROTTLE_MS = 200L
    private const val INSTALL_LOG_BATCH_MAX_CHARS = 2048

    const val DEFAULT_BATCH_SIZE = 512
    const val DEFAULT_UBATCH_SIZE = 256
    const val LOCAL_PROFILE_ID = "local-huggingface"
    const val LOCAL_PROFILE_NAME = "Local (llama.cpp)"

    private val SERVER_LOCK = Any()
    private val INSTALLING = AtomicBoolean(false)
    private val STARTING = AtomicBoolean(false)
    private val TRIM_STOPPING = AtomicBoolean(false)
    private val IN_FLIGHT_REQUESTS = AtomicInteger(0)
    // Tracks in-flight request leases held by the current thread so switching models or checking
    // /health on the same request thread never self-deadlocks against its own lease.
    private val THREAD_IN_FLIGHT_LEASES = object : ThreadLocal<Int>() {
        override fun initialValue(): Int = 0
    }

    private val LIFECYCLE_SEQ = AtomicInteger(1)
    private val LIFECYCLE_EXECUTOR = ThreadPoolExecutor(
        4,
        4,
        60L,
        TimeUnit.SECONDS,
        LinkedBlockingQueue(),
        ThreadFactory { r ->
            Thread(r, "AgyLlamaLifecycle-${LIFECYCLE_SEQ.getAndIncrement()}").apply {
                isDaemon = true
            }
        }
    ).apply {
        allowCoreThreadTimeOut(true)
    }

    private val TRIM_SEQ = AtomicInteger(1)
    private val TRIM_EXECUTOR = ThreadPoolExecutor(
        2,
        2,
        30L,
        TimeUnit.SECONDS,
        LinkedBlockingQueue(),
        ThreadFactory { r ->
            Thread(r, "AgyLlamaTrim-${TRIM_SEQ.getAndIncrement()}").apply {
                isDaemon = true
            }
        }
    ).apply {
        allowCoreThreadTimeOut(true)
    }

    private val HELPER_SEQ = AtomicInteger(1)
    private val HELPER_EXECUTOR = ThreadPoolExecutor(
        4,
        4,
        30L,
        TimeUnit.SECONDS,
        LinkedBlockingQueue(),
        ThreadFactory { r ->
            Thread(r, "AgyLlamaHelper-${HELPER_SEQ.getAndIncrement()}").apply {
                isDaemon = true
            }
        }
    ).apply {
        allowCoreThreadTimeOut(true)
    }

    @Volatile private var serverProcess: Process? = null
    @Volatile private var liteRtHttpServer: LiteRtLmHttpServer? = null
    @Volatile private var loadedModelId: String = ""
    @Volatile private var loadedEngine: String = "" // "" | llama.cpp | litert-lm
    @Volatile private var loadedFormat: String = "" // "" | gguf | litertlm | litert
    @Volatile private var loadedBackend: String = ""
    @Volatile private var requestedBackendLoaded: String = ""
    @Volatile private var loadedDeviceId: String = ""
    @Volatile private var loadedNpuActive: Boolean = false
    @Volatile private var loadedNpuName: String = ""
    @Volatile private var lastFallbackReason: String = ""
    @Volatile private var activePort: Int = LocalModelStore.DEFAULT_PORT
    @Volatile private var effectiveContextSize: Int = 0
    @Volatile private var requestedContextSize: Int = 0
    @Volatile private var loadedThreads: Int = 0
    @Volatile private var loadedKvQuant: String = ""
    @Volatile private var loadedReasoningBudget: Int = LocalModelStore.DEFAULT_REASONING_BUDGET
    @Volatile private var serverState: String = "stopped" // stopped | starting | running | error
    @Volatile private var lastError: String = ""
    @Volatile private var lastPreflightWarning: String = ""
    @Volatile private var lastActivityMs: Long = 0L
    @Volatile private var startedAtMs: Long = 0L
    @Volatile private var idleWatcherThread: Thread? = null
    @Volatile private var idleTimeoutSecCached: Int = LocalModelStore.DEFAULT_IDLE_TIMEOUT_SEC

    fun interface EventEmitter {
        fun onEvent(event: JSONObject?)
    }

    internal class RamPreflightResult(
        @JvmField val ok: Boolean,
        @JvmField val resolvedCtxSize: Int,
        @JvmField val clamped: Boolean,
        @JvmField val estimatedRamMb: Long,
        @JvmField val safeBudgetMb: Long,
        warning: String?,
        error: String?
    ) {
        @JvmField val warning: String = warning ?: ""
        @JvmField val error: String = error ?: ""
    }

    internal data class BackendLaunchPlan(
        val requestedBackend: String,
        val effectiveBackend: String,
        val deviceArg: String,
        val offloadLayers: Int,
        val npuActive: Boolean,
        val npuName: String,
        val fallbackUsed: Boolean,
        val fallbackReason: String,
        val extraEnv: Map<String, String>
    )

    private fun safeLogW(msg: String) {
        try {
            Log.w(TAG, msg)
        } catch (_: Throwable) {
        }
    }

    private fun safeLogI(msg: String) {
        try {
            Log.i(TAG, msg)
        } catch (_: Throwable) {
        }
    }

    private fun safeLogE(msg: String) {
        try {
            Log.e(TAG, msg)
        } catch (_: Throwable) {
        }
    }

    @JvmStatic
    fun getPrefixDir(ctx: Context): File = File(ctx.filesDir, "usr")

    @JvmStatic
    fun getLlamaServerBinary(ctx: Context): File = File(File(getPrefixDir(ctx), "bin"), "llama-server")

    @JvmStatic
    fun getPkgBinary(ctx: Context): File = File(File(getPrefixDir(ctx), "bin"), "pkg")

    @JvmStatic
    fun getLogFile(ctx: Context): File {
        val logDir = File(ctx.filesDir, "logs")
        if (!logDir.exists()) {
            logDir.mkdirs()
        }
        return File(logDir, "llama-server.log")
    }

    @JvmStatic
    fun isRuntimeInstalled(ctx: Context): Boolean {
        val bin = getLlamaServerBinary(ctx)
        return bin.isFile && bin.canExecute()
    }

    /**
     * Builds the canonical `pkg` installation/repair command for `llama-cpp`
     * and its shared-library runtime dependencies (`openssl`, `libcurl`, `curl`,
     * `libc++`) plus optional GPU backend packages.
     */
    @JvmStatic
    internal fun buildRuntimeInstallCommand(backend: String?): String {
        val norm = backend?.trim()?.lowercase(Locale.US) ?: "cpu"
        val extraPkg = when (norm) {
            "vulkan" -> " llama-cpp-backend-vulkan vulkan-loader-android"
            "opencl" -> " llama-cpp-backend-opencl ocl-icd"
            else -> ""
        }
        return "pkg update && pkg install openssl libcurl curl libc++ llama-cpp$extraPkg"
    }

    /**
     * Extracts the most recent Android dynamic linker failure line from process output or logs,
     * or returns an empty string when no linker failure is present.
     */
    @JvmStatic
    internal fun extractLinkerError(text: String?): String {
        if (text.isNullOrEmpty()) {
            return ""
        }
        val lines = text.split('\n')
        for (i in lines.indices.reversed()) {
            val line = lines[i].trim()
            if (line.isEmpty()) {
                continue
            }
            if (line.contains("CANNOT LINK EXECUTABLE") ||
                line.contains("dlopen failed:") ||
                (line.contains("library \"") && line.contains("\" not found"))
            ) {
                return if (line.length > 280) line.substring(0, 280) else line
            }
        }
        return ""
    }

    /**
     * Reads newly appended bytes from `logFile` starting at `offset`, capped to `maxBytes`.
     */
    @JvmStatic
    internal fun readLogFromOffset(logFile: File?, offset: Long, maxBytes: Int): String {
        if (logFile == null || !logFile.isFile || maxBytes <= 0) {
            return ""
        }
        return try {
            RandomAccessFile(logFile, "r").use { raf ->
                val len = raf.length()
                var start = maxOf(0L, offset)
                if (start >= len) {
                    return ""
                }
                var avail = len - start
                if (avail > maxBytes) {
                    start = len - maxBytes
                    avail = maxBytes.toLong()
                }
                val toRead = avail.toInt()
                raf.seek(start)
                val buf = ByteArray(toRead)
                raf.readFully(buf)
                String(buf, StandardCharsets.UTF_8)
            }
        } catch (_: Throwable) {
            ""
        }
    }

    /**
     * Verifies `llama-server --version` links and executes cleanly under `$PREFIX/lib`.
     * Returns an empty string on success or a concise failure message on linker/execution failure.
     */
    private fun probeRuntimeExecutable(ctx: Context, timeoutMs: Int): String {
        val prefixDir = getPrefixDir(ctx)
        val bin = getLlamaServerBinary(ctx)
        if (!bin.isFile || !bin.canExecute()) {
            return "llama-server binary not found or not executable."
        }
        var proc: Process? = null
        return try {
            val pb = ProcessBuilder(bin.absolutePath, "--version")
            val env = pb.environment()
            env["HOME"] = ctx.filesDir.absolutePath
            env["PREFIX"] = prefixDir.absolutePath
            env["LD_LIBRARY_PATH"] = File(prefixDir, "lib").absolutePath
            pb.directory(ctx.filesDir)
            pb.redirectErrorStream(true)
            proc = pb.start()

            val pRef = proc
            val cap = ByteArrayOutputStream()
            val readerFuture = HELPER_EXECUTOR.submit {
                try {
                    pRef.inputStream.use { input ->
                        val buf = ByteArray(1024)
                        var total = 0
                        while (true) {
                            val n = input.read(buf)
                            if (n == -1) break
                            val keep = minOf(n, 16384 - total)
                            if (keep > 0) {
                                cap.write(buf, 0, keep)
                                total += keep
                            }
                        }
                    }
                } catch (_: Throwable) {
                }
            }

            val finished = waitForCompat(proc, maxOf(2_000, timeoutMs).toLong())
            if (!finished) {
                destroyForciblyCompat(proc)
                return "Timed out probing llama-server --version."
            }
            try {
                readerFuture.get(1_000L, TimeUnit.MILLISECONDS)
            } catch (_: InterruptedException) {
                Thread.currentThread().interrupt()
            } catch (_: Throwable) {
            }
            val out = String(cap.toByteArray(), StandardCharsets.UTF_8).trim()
            val linkerErr = extractLinkerError(out)
            if (linkerErr.isNotEmpty()) {
                return linkerErr
            }
            val code = proc.exitValue()
            if (code != 0) {
                return "llama-server --version exited with code $code" +
                    if (out.isEmpty()) "" else ": ${if (out.length > 200) out.substring(0, 200) else out}"
            }
            ""
        } catch (e: Exception) {
            e.message ?: "Failed to execute llama-server --version"
        } finally {
            if (proc != null && isAlive(proc)) {
                destroyForciblyCompat(proc)
            }
        }
    }

    @JvmStatic
    fun getAvailableBackends(ctx: Context): JSONObject {
        val out = JSONObject()
        val libDir = File(getPrefixDir(ctx), "lib")
        val vulkan = File(libDir, "libggml-vulkan.so").isFile
        val opencl = File(libDir, "libggml-opencl.so").isFile
        val probe = LocalAcceleratorDetector.probeRuntimeDevices(ctx)
        val npuHw = LocalAcceleratorDetector.detectHardwareNpu()
        val liteRtNpu = LiteRtLmRuntimeStore.isInstalled(ctx) &&
            LiteRtLmRuntimeStore.hasNpuDispatchForVendor(ctx, npuHw.vendor)
        val liteRtGpu = LiteRtLmRuntimeStore.hasGpuAccelerator(ctx)
        val npu = probe.nativeNpuSupported || liteRtNpu
        try {
            out.put("cpu", true)
            out.put("gpu", liteRtGpu || vulkan || opencl || probe.preferredVulkanDevice != null || probe.preferredOpenClDevice != null)
            out.put("vulkan", vulkan || probe.preferredVulkanDevice != null)
            out.put("opencl", opencl || probe.preferredOpenClDevice != null)
            out.put("npu", npu)
        } catch (_: Exception) {
        }
        return out
    }

    @JvmStatic
    internal fun resolveNpuFallbackBackend(probe: LocalAcceleratorDetector.RuntimeDeviceProbeResult): String {
        if (probe.preferredVulkanDevice != null || probe.hasVulkanBackendLib) {
            return "vulkan"
        }
        if (probe.preferredOpenClDevice != null || probe.hasOpenClBackendLib) {
            return "opencl"
        }
        return "cpu"
    }

    /**
     * Resolves the requested accelerator (`cpu` | `vulkan` | `opencl` | `npu`) into a concrete
     * launch plan with exact `--device` selection when native NPU/GPU devices exist, or a safe
     * graceful fallback when the runtime binary does not expose a native NPU backend.
     */
    @JvmStatic
    internal fun resolveBackendLaunchPlan(
        requestedBackend: String?,
        hw: LocalAcceleratorDetector.NpuHardwareInfo,
        probe: LocalAcceleratorDetector.RuntimeDeviceProbeResult
    ): BackendLaunchPlan {
        val req = normalizeRuntimeMode(requestedBackend).ifEmpty { LocalModelStore.DEFAULT_BACKEND }
        val hwName = if (hw.detected && hw.name.isNotBlank()) hw.name else "NPU"

        if (isNpuBackend(req)) {
            val npuDev = probe.preferredNpuDevice
            if (npuDev != null) {
                val extraEnv = LinkedHashMap<String, String>()
                val lowerId = npuDev.id.lowercase(Locale.US)
                val lowerDesc = npuDev.description.lowercase(Locale.US)
                if (lowerId.startsWith("htp") || lowerId.startsWith("hexagon") || lowerId.startsWith("qnn") ||
                    lowerDesc.contains("hexagon") || lowerDesc.contains("qnn")
                ) {
                    extraEnv["GGML_HEXAGON_NPU"] = "1"
                    val dspDirs = listOf("/vendor/lib/rfsa/adsp", "/vendor/dsp/cdsp", "/system/lib/rfsa/adsp")
                        .filter { path ->
                            try {
                                File(path).isDirectory
                            } catch (_: Throwable) {
                                false
                            }
                        }
                    if (dspDirs.isNotEmpty()) {
                        extraEnv["ADSP_LIBRARY_PATH"] = dspDirs.joinToString(";")
                    }
                } else {
                    extraEnv["GGML_NNAPI_ENABLE"] = "1"
                    extraEnv["ANDROID_NNAPI_PREFER_NPU"] = "1"
                }
                return BackendLaunchPlan(
                    requestedBackend = "npu",
                    effectiveBackend = "npu",
                    deviceArg = npuDev.id,
                    offloadLayers = 99,
                    npuActive = true,
                    npuName = if (hw.detected) hwName else npuDev.description.ifBlank { npuDev.id },
                    fallbackUsed = false,
                    fallbackReason = "",
                    extraEnv = extraEnv
                )
            }

            val fallback = resolveNpuFallbackBackend(probe)
            val fallbackDevice = when (fallback) {
                "vulkan" -> probe.preferredVulkanDevice?.id ?: ""
                "opencl" -> probe.preferredOpenClDevice?.id ?: ""
                else -> ""
            }
            val fallbackLabel = fallback.uppercase(Locale.US)
            val reason = if (hw.detected) {
                val missingKind = if (hw.kind == "tpu" || hw.kind == "nnapi") "${hwName}/NNAPI" else hwName
                "NPU ($hwName) requested; runtime binary has no native $missingKind backend -> falling back to $fallbackLabel"
            } else {
                "NPU requested; no NPU hardware or native NPU runtime backend detected -> falling back to $fallbackLabel"
            }
            return BackendLaunchPlan(
                requestedBackend = "npu",
                effectiveBackend = fallback,
                deviceArg = fallbackDevice,
                offloadLayers = if (isGpuBackend(fallback)) 99 else 0,
                npuActive = false,
                npuName = hwName,
                fallbackUsed = true,
                fallbackReason = reason,
                extraEnv = emptyMap()
            )
        }

        if (isGpuBackend(req)) {
            if (req == "gpu") {
                val mapped = resolveNpuFallbackBackend(probe)
                if (mapped == "cpu") {
                    return BackendLaunchPlan(
                        requestedBackend = "gpu",
                        effectiveBackend = "cpu",
                        deviceArg = "",
                        offloadLayers = 0,
                        npuActive = false,
                        npuName = hwName,
                        fallbackUsed = true,
                        fallbackReason = "GPU requested; no Vulkan/OpenCL llama.cpp backend installed -> falling back to CPU",
                        extraEnv = emptyMap()
                    )
                }
                val mappedDev = when (mapped) {
                    "vulkan" -> probe.preferredVulkanDevice?.id ?: ""
                    "opencl" -> probe.preferredOpenClDevice?.id ?: ""
                    else -> ""
                }
                return BackendLaunchPlan(
                    requestedBackend = "gpu",
                    effectiveBackend = mapped,
                    deviceArg = mappedDev,
                    offloadLayers = 99,
                    npuActive = false,
                    npuName = hwName,
                    fallbackUsed = false,
                    fallbackReason = "",
                    extraEnv = emptyMap()
                )
            }
            val gpuDev = when (req) {
                "vulkan" -> probe.preferredVulkanDevice?.id ?: ""
                "opencl" -> probe.preferredOpenClDevice?.id ?: ""
                else -> ""
            }
            return BackendLaunchPlan(
                requestedBackend = req,
                effectiveBackend = req,
                deviceArg = gpuDev,
                offloadLayers = 99,
                npuActive = false,
                npuName = hwName,
                fallbackUsed = false,
                fallbackReason = "",
                extraEnv = emptyMap()
            )
        }

        return BackendLaunchPlan(
            requestedBackend = "cpu",
            effectiveBackend = "cpu",
            deviceArg = "",
            offloadLayers = 0,
            npuActive = false,
            npuName = hwName,
            fallbackUsed = false,
            fallbackReason = "",
            extraEnv = emptyMap()
        )
    }

    @JvmStatic
    fun beginRequest() {
        IN_FLIGHT_REQUESTS.incrementAndGet()
        THREAD_IN_FLIGHT_LEASES.set((THREAD_IN_FLIGHT_LEASES.get() ?: 0) + 1)
        lastActivityMs = System.currentTimeMillis()
    }

    @JvmStatic
    fun endRequest() {
        val value = IN_FLIGHT_REQUESTS.decrementAndGet()
        if (value < 0) {
            IN_FLIGHT_REQUESTS.set(0)
        }
        val rem = (THREAD_IN_FLIGHT_LEASES.get() ?: 0) - 1
        if (rem <= 0) {
            THREAD_IN_FLIGHT_LEASES.remove()
        } else {
            THREAD_IN_FLIGHT_LEASES.set(rem)
        }
        lastActivityMs = System.currentTimeMillis()
    }

    @JvmStatic
    internal fun getInFlightRequestCount(): Int = maxOf(0, IN_FLIGHT_REQUESTS.get())

    /** In-flight requests held by threads OTHER than the current thread. */
    @JvmStatic
    internal fun getOtherInFlightRequestCount(): Int {
        val total = maxOf(0, IN_FLIGHT_REQUESTS.get())
        val own = maxOf(0, THREAD_IN_FLIGHT_LEASES.get() ?: 0)
        return maxOf(0, total - own)
    }

    @JvmStatic
    internal fun getLastActivityMsForTest(): Long = lastActivityMs

    @JvmStatic
    internal fun resetInFlightForTest() {
        IN_FLIGHT_REQUESTS.set(0)
        THREAD_IN_FLIGHT_LEASES.remove()
    }

    /**
     * Pure helper for determining whether the running server should be unloaded for inactivity.
     */
    @JvmStatic
    internal fun shouldUnloadForIdle(nowMs: Long, lastRequestMs: Long, idleTimeoutSec: Int, inFlight: Int): Boolean {
        if (idleTimeoutSec <= 0 || inFlight > 0 || lastRequestMs <= 0L) {
            return false
        }
        return (nowMs - lastRequestMs) >= (idleTimeoutSec * 1000L)
    }

    /**
     * Builds the canonical `llama-server` argv list with default reasoning budget.
     */
    @JvmStatic
    fun buildServerCommand(
        binaryPath: String,
        port: Int,
        modelPath: String,
        modelId: String,
        contextSize: Int,
        threads: Int,
        kvCacheQuant: String,
        backend: String?
    ): List<String> {
        return buildServerCommand(
            binaryPath, port, modelPath, modelId,
            contextSize, threads, kvCacheQuant, backend, LocalModelStore.DEFAULT_REASONING_BUDGET
        )
    }

    /**
     * Builds the canonical `llama-server` argv list with mobile batch/ubatch caps
     * and explicit reasoning budget control.
     */
    @JvmStatic
    fun buildServerCommand(
        binaryPath: String,
        port: Int,
        modelPath: String,
        modelId: String,
        contextSize: Int,
        threads: Int,
        kvCacheQuant: String,
        backend: String?,
        reasoningBudget: Int
    ): List<String> {
        return buildServerCommand(
            binaryPath, port, modelPath, modelId,
            contextSize, threads, kvCacheQuant, backend, reasoningBudget, null
        )
    }

    /**
     * Builds the canonical `llama-server` argv list with optional explicit `--device` offload target
     * for NPU (Hexagon/QNN/NNAPI/TPU) or GPU backends.
     */
    @JvmStatic
    fun buildServerCommand(
        binaryPath: String,
        port: Int,
        modelPath: String,
        modelId: String,
        contextSize: Int,
        threads: Int,
        kvCacheQuant: String,
        backend: String?,
        reasoningBudget: Int,
        deviceId: String?
    ): List<String> {
        val clampedBudget = clampReasoningBudget(reasoningBudget)
        val cleanDevice = deviceId?.trim().orEmpty()
        val hasSafeDevice = LocalAcceleratorDetector.isSafeDeviceId(cleanDevice)
        val offload = isGpuBackend(backend) || (isNpuBackend(backend) && hasSafeDevice)
        val cmd = ArrayList<String>(36)
        cmd.add(binaryPath)
        cmd.add("--host")
        cmd.add("127.0.0.1")
        cmd.add("--port")
        cmd.add(port.toString())
        cmd.add("-m")
        cmd.add(modelPath)
        cmd.add("-a")
        cmd.add(modelId)
        cmd.add("-c")
        cmd.add(contextSize.toString())
        cmd.add("-np")
        cmd.add("1")
        cmd.add("-b")
        cmd.add(DEFAULT_BATCH_SIZE.toString())
        cmd.add("-ub")
        cmd.add(DEFAULT_UBATCH_SIZE.toString())
        cmd.add("-t")
        cmd.add(threads.toString())
        cmd.add("-tb")
        cmd.add(threads.toString())
        cmd.add("--jinja")
        cmd.add("--cache-reuse")
        cmd.add("256")
        cmd.add("-ctk")
        cmd.add(kvCacheQuant)
        cmd.add("-ctv")
        cmd.add(kvCacheQuant)
        cmd.add("--flash-attn")
        cmd.add("auto")
        if (hasSafeDevice && offload) {
            cmd.add("--device")
            cmd.add(cleanDevice)
        }
        cmd.add("-ngl")
        cmd.add(if (offload) "99" else "0")
        cmd.add("--reasoning-budget")
        cmd.add(clampedBudget.toString())
        return cmd
    }

    @JvmStatic
    internal fun clampReasoningBudget(budget: Int): Int {
        if (budget < -1) return -1
        if (budget > 32768) return 32768
        return budget
    }

    /**
     * Estimates KV-cache RAM usage in MB for a given GGUF model size, context window, and KV quantization.
     */
    @JvmStatic
    fun estimateKvCacheMb(modelSizeBytes: Long, ctxSize: Int, kvCacheQuant: String?): Long {
        val safeCtx = maxOf(1024, ctxSize).toLong()
        val modelMb = maxOf(1L, (modelSizeBytes + MB - 1L) / MB)
        val kbPerTokF16 = 88.0 + minOf(200.0, modelMb * 0.028)
        val q = kvCacheQuant?.trim()?.lowercase(Locale.US) ?: LocalModelStore.DEFAULT_KV_CACHE_QUANT
        val quantRatio = when (q) {
            "f16" -> 1.0
            "q4_0" -> 0.28125
            else -> 0.53125
        }
        val kvMb = (kbPerTokF16 * quantRatio * safeCtx) / 1024.0
        return maxOf(16L, Math.round(kvMb))
    }

    /**
     * Estimates total native RSS required (weights + KV cache + 350 MB runtime/compute buffers).
     */
    @JvmStatic
    fun estimateRequiredRamMb(modelSizeBytes: Long, ctxSize: Int, kvCacheQuant: String?): Long {
        val modelMb = maxOf(1L, (modelSizeBytes + MB - 1L) / MB)
        val weightsMb = Math.round(modelMb * 1.05)
        val kvMb = estimateKvCacheMb(modelSizeBytes, ctxSize, kvCacheQuant)
        val runtimeOverheadMb = 350L
        return weightsMb + kvMb + runtimeOverheadMb
    }

    /**
     * Pre-flight RAM/KV guard: auto-clamps `requestedCtxSize` down when feasible,
     * or rejects cleanly before spawning `llama-server` to prevent Android `lmkd` SIGKILL.
     */
    @JvmStatic
    internal fun evaluateMemoryPreflight(
        modelSizeBytes: Long,
        requestedCtxSize: Int,
        kvCacheQuant: String?,
        totalRamMb: Long,
        availRamMb: Long,
        swapFreeMb: Long
    ): RamPreflightResult {
        val safeReqCtx = clampContextSize(requestedCtxSize)
        val reqEstMb = estimateRequiredRamMb(modelSizeBytes, safeReqCtx, kvCacheQuant)
        if (availRamMb <= 0L && totalRamMb <= 0L) {
            return RamPreflightResult(true, safeReqCtx, false, reqEstMb, 0L, "", "")
        }

        val swapHeadroomMb = if (swapFreeMb > 0L) {
            minOf(512L, swapFreeMb / 4L)
        } else if (totalRamMb > 0L) {
            minOf(256L, totalRamMb / 24L)
        } else {
            0L
        }

        var safeBudgetMb = if (availRamMb > 0L) {
            val combined = availRamMb + swapHeadroomMb
            if (totalRamMb > 0L) minOf(combined, Math.round(totalRamMb * 0.75)) else combined
        } else {
            Math.round(totalRamMb * 0.65)
        }

        if (reqEstMb <= safeBudgetMb) {
            return RamPreflightResult(true, safeReqCtx, false, reqEstMb, safeBudgetMb, "", "")
        }

        val fallbackCandidates = intArrayOf(16384, 8192, 4096)
        for (cand in fallbackCandidates) {
            if (cand >= safeReqCtx) {
                continue
            }
            val candEstMb = estimateRequiredRamMb(modelSizeBytes, cand, kvCacheQuant)
            if (candEstMb <= safeBudgetMb) {
                val warn = "Available RAM (~$availRamMb MB) too tight for ctx $safeReqCtx " +
                    "(~$reqEstMb MB needed); auto-clamped to ctx $cand " +
                    "(~$candEstMb MB) to prevent LMK Force Close."
                return RamPreflightResult(true, cand, true, candEstMb, safeBudgetMb, warn, "")
            }
        }

        val minCtx = minOf(safeReqCtx, 4096)
        val minEstMb = estimateRequiredRamMb(modelSizeBytes, minCtx, kvCacheQuant)
        val err = "RAM tidak cukup / Insufficient RAM to load model (~$minEstMb MB needed at ctx $minCtx, " +
            "safe budget ~$safeBudgetMb MB from $availRamMb MB available). " +
            "Choose a smaller model (e.g. Qwen3 1.7B) or close other apps to prevent Android LMK Force Close."
        return RamPreflightResult(false, minCtx, false, minEstMb, safeBudgetMb, "", err)
    }

    /**
     * Checks whether a running server's backend satisfies `requestedBackend`,
     * accounting for a previous GPU->CPU or NPU->GPU/CPU fallback so requests do not loop restarting.
     */
    @JvmStatic
    internal fun isBackendCompatibleWithRunning(
        requestedBackend: String?,
        currentLoadedBackend: String?,
        currentRequestedBackend: String?
    ): Boolean {
        val req = normalizeRuntimeMode(requestedBackend)
        val loaded = normalizeRuntimeMode(currentLoadedBackend)
        val prevReq = normalizeRuntimeMode(currentRequestedBackend)
        if (req.isEmpty()) {
            return loaded.isNotEmpty()
        }
        if (req == loaded) {
            return true
        }
        if (isGpuBackend(req) && loaded == "gpu") {
            return true
        }
        if (prevReq.isNotEmpty() && req == prevReq) {
            if ("cpu" == loaded) {
                return true
            }
            if ("npu" == req && ("vulkan" == loaded || "opencl" == loaded || "gpu" == loaded)) {
                return true
            }
            if ("gpu" == req && ("vulkan" == loaded || "opencl" == loaded)) {
                return true
            }
        }
        return false
    }

    /**
     * Pure reuse decision helper protecting active inference from mid-flight kills and
     * preventing GPU->CPU fallback restart loops.
     */
    @JvmStatic
    internal fun shouldReuseRunningServer(
        processAlive: Boolean,
        targetModelId: String?,
        currentLoadedModelId: String?,
        requestedBackend: String?,
        currentLoadedBackend: String?,
        currentRequestedBackend: String?,
        targetPort: Int,
        currentActivePort: Int,
        ctxMatches: Boolean,
        launchParamsMatch: Boolean,
        inFlight: Int,
        healthOk: Boolean,
        reuseForRequest: Boolean
    ): Boolean {
        if (!processAlive || targetModelId == null || targetModelId != currentLoadedModelId ||
            targetPort != currentActivePort
        ) {
            return false
        }
        if (inFlight > 0) {
            return true
        }
        if (reuseForRequest) {
            return healthOk
        }
        return isBackendCompatibleWithRunning(requestedBackend, currentLoadedBackend, currentRequestedBackend) &&
            ctxMatches &&
            launchParamsMatch &&
            healthOk
    }

    @JvmStatic
    fun isServerRunning(): Boolean = isProcessAlive() && "running" == serverState

    @JvmStatic
    fun getLoadedModelId(): String = if (isProcessAlive()) loadedModelId else ""

    @JvmStatic
    fun getEffectiveContextSize(): Int = if (isProcessAlive()) effectiveContextSize else 0

    @JvmStatic
    fun getEffectiveContextSize(modelId: String?): Int {
        if (!isProcessAlive()) return 0
        if (modelId.isNullOrBlank() || modelId.trim() == loadedModelId) {
            return effectiveContextSize
        }
        return 0
    }

    @JvmStatic
    fun updateIdleTimeoutSec(sec: Int) {
        idleTimeoutSecCached = maxOf(0, sec)
    }

    private fun isGpuBackend(backend: String?): Boolean {
        if (backend == null) {
            return false
        }
        val b = backend.trim().lowercase(Locale.US)
        return "vulkan" == b || "opencl" == b || "gpu" == b
    }

    private fun isNpuBackend(backend: String?): Boolean {
        if (backend == null) {
            return false
        }
        return "npu" == backend.trim().lowercase(Locale.US)
    }

    private fun normalizeRuntimeMode(runtimeMode: String?): String {
        return runtimeMode?.trim()?.lowercase(Locale.US) ?: ""
    }

    private fun isSupportedRuntimeMode(mode: String?): Boolean {
        return "cpu" == mode || "vulkan" == mode || "opencl" == mode || "npu" == mode || "gpu" == mode
    }

    private fun clampContextSize(ctxSize: Int): Int {
        if (ctxSize < 1024) return 1024
        if (ctxSize > 131072) return 131072
        return ctxSize
    }

    @JvmStatic
    fun getStatusJsonObject(): JSONObject {
        val server = JSONObject()
        try {
            val running = isProcessAlive()
            if (!running && "running" == serverState) {
                serverState = "stopped"
                loadedModelId = ""
                loadedEngine = ""
                loadedFormat = ""
                loadedBackend = ""
                requestedBackendLoaded = ""
                loadedDeviceId = ""
                loadedNpuActive = false
                loadedNpuName = ""
                lastFallbackReason = ""
                effectiveContextSize = 0
                requestedContextSize = 0
                loadedThreads = 0
                loadedKvQuant = ""
            }
            server.put("state", serverState)
            server.put("running", running)
            server.put("port", activePort)
            server.put("baseUrl", "http://127.0.0.1:$activePort/v1")
            server.put("loadedModelId", loadedModelId)
            server.put("engine", loadedEngine)
            server.put("loadedFormat", loadedFormat)
            server.put("loadedBackend", loadedBackend)
            server.put("requestedBackend", requestedBackendLoaded)
            server.put("activeDevice", loadedDeviceId)
            server.put("npuActive", loadedNpuActive)
            server.put("npuName", loadedNpuName)
            server.put("fallbackReason", lastFallbackReason)
            server.put("effectiveContextSize", effectiveContextSize)
            server.put("reasoningBudget", loadedReasoningBudget)
            server.put("inFlightRequests", maxOf(0, IN_FLIGHT_REQUESTS.get()))
            server.put("lastActivityMs", lastActivityMs)
            server.put("startedAtMs", startedAtMs)
            server.put("lastError", lastError)
            server.put("warning", lastPreflightWarning)
        } catch (_: Exception) {
        }
        return server
    }

    @JvmStatic
    fun readRecentLogTail(ctx: Context?, maxBytes: Int): String {
        if (ctx == null || maxBytes <= 0) {
            return ""
        }
        val logFile = getLogFile(ctx)
        if (!logFile.isFile || logFile.length() <= 0L) {
            return ""
        }
        return try {
            RandomAccessFile(logFile, "r").use { raf ->
                val len = raf.length()
                val start = maxOf(0L, len - maxBytes)
                val toRead = minOf(maxBytes.toLong(), len - start).toInt()
                if (toRead <= 0) {
                    return ""
                }
                raf.seek(start)
                val buf = ByteArray(toRead)
                raf.readFully(buf)
                var text = String(buf, StandardCharsets.UTF_8)
                if (start > 0L) {
                    val nl = text.indexOf('\n')
                    if (nl >= 0 && nl + 1 < text.length) {
                        text = text.substring(nl + 1)
                    }
                }
                text
            }
        } catch (_: Throwable) {
            ""
        }
    }

    @JvmStatic
    fun getStateJson(ctx: Context?): JSONObject {
        val state = JSONObject()
        try {
            if (ctx == null) {
                state.put("ok", false)
                state.put("error", "Application context unavailable")
                return state
            }
            val res = LocalModelStore.readDeviceResources(ctx)
            val cfg = LocalModelStore.loadConfig(ctx)
            val downloaded = LocalModelStore.getDownloadedModels(ctx)
            val npuHw = LocalAcceleratorDetector.detectHardwareNpu()
            val probe = LocalAcceleratorDetector.probeRuntimeDevices(ctx)
            val fallbackBackend = resolveNpuFallbackBackend(probe)
            val liteRtStatus = LiteRtLmRuntimeStore.getStatusJson(ctx, npuHw)
            val liteRtInstalled = liteRtStatus.optBoolean("installed", false)
            val liteRtNpuReady = liteRtStatus.optBoolean("npuReady", false)
            val liteRtGpuReady = liteRtStatus.optBoolean("gpuReady", false)
            val backendsObj = JSONObject()
            backendsObj.put("cpu", true)
            backendsObj.put(
                "gpu",
                liteRtGpuReady || probe.hasVulkanBackendLib || probe.preferredVulkanDevice != null ||
                    probe.hasOpenClBackendLib || probe.preferredOpenClDevice != null
            )
            backendsObj.put("vulkan", probe.hasVulkanBackendLib || probe.preferredVulkanDevice != null)
            backendsObj.put("opencl", probe.hasOpenClBackendLib || probe.preferredOpenClDevice != null)
            backendsObj.put("npu", probe.nativeNpuSupported || liteRtNpuReady)

            val runtime = JSONObject()
            runtime.put("installed", isRuntimeInstalled(ctx))
            runtime.put("installing", INSTALLING.get())
            runtime.put("binaryPath", getLlamaServerBinary(ctx).absolutePath)
            runtime.put("backends", backendsObj)
            runtime.put("litert", liteRtStatus)
            runtime.put(
                "npu",
                LocalAcceleratorDetector.buildRuntimeNpuJson(
                    npuHw,
                    probe,
                    fallbackBackend,
                    liteRtInstalled,
                    liteRtNpuReady
                )
            )

            val recentLog = readRecentLogTail(ctx, RECENT_LOG_TAIL_BYTES)
            var activeLinkerErr = if ("error" == serverState) extractLinkerError(lastError) else ""
            if ("error" == serverState &&
                activeLinkerErr.isEmpty() &&
                lastError.contains("llama-server exited with code")
            ) {
                activeLinkerErr = extractLinkerError(recentLog)
            }
            runtime.put("linkerError", activeLinkerErr)
            runtime.put("needsRepair", activeLinkerErr.isNotEmpty())

            val serverObj = getStatusJsonObject()
            if (serverObj.optString("npuName", "").isEmpty() && npuHw.name.isNotEmpty()) {
                serverObj.put("npuName", npuHw.name)
            }
            serverObj.put("recentLog", recentLog)

            state.put("ok", true)
            state.put("runtime", runtime)
            state.put("server", serverObj)
            state.put("recentLog", recentLog)
            state.put("settings", LocalModelStore.toRedactedSettingsJson(cfg))
            state.put("device", res.toJson())
            state.put(
                "catalog",
                HuggingFaceCatalog.getCuratedCatalogJson(res.totalRamMb, res.availRamMb, res.freeStorageMb)
            )
            state.put("models", downloaded)
            state.put("activeDownloads", LocalModelStore.getActiveDownloadsSnapshot())
        } catch (_: Exception) {
            try {
                state.put("ok", false)
                state.put("error", "Failed to read local LLM state")
            } catch (_: Exception) {
            }
        }
        return state
    }

    @Throws(IOException::class, InterruptedException::class)
    private fun runPkgRuntimeInstall(
        ctx: Context,
        normBackend: String,
        emitter: EventEmitter?,
        timeoutMs: Long
    ) {
        val homeDir = ctx.filesDir
        val prefixDir = getPrefixDir(ctx)
        val pkgBin = getPkgBinary(ctx)
        if (!pkgBin.isFile) {
            throw IOException("Package manager binary not found at ${pkgBin.absolutePath}")
        }
        val installCmd = buildRuntimeInstallCommand(normBackend)
        emitEvent(emitter, "install_start", "Running: $installCmd")

        val pb = ProcessBuilder(
            File(File(prefixDir, "bin"), "bash").absolutePath,
            "-c",
            installCmd
        )
        val env = pb.environment()
        env["HOME"] = homeDir.absolutePath
        env["PREFIX"] = prefixDir.absolutePath
        env["PATH"] = "${File(prefixDir, "bin").absolutePath}:/system/bin"
        env["LD_LIBRARY_PATH"] = File(prefixDir, "lib").absolutePath
        pb.directory(homeDir)
        pb.redirectErrorStream(true)

        val proc = pb.start()
        val timedOut = AtomicBoolean(false)
        val watchdogFuture = if (timeoutMs > 0L) {
            HELPER_EXECUTOR.submit {
                try {
                    if (!waitForCompat(proc, timeoutMs)) {
                        timedOut.set(true)
                        destroyForciblyCompat(proc)
                    }
                } catch (_: InterruptedException) {
                }
            }
        } else {
            null
        }

        val br = BufferedReader(InputStreamReader(proc.inputStream, StandardCharsets.UTF_8))
        val logBatch = StringBuilder()
        var lastEmitMs = 0L
        try {
            while (true) {
                val line = br.readLine() ?: break
                if (emitter == null) {
                    continue
                }
                if (logBatch.isNotEmpty()) {
                    logBatch.append('\n')
                }
                logBatch.append(line)
                val now = System.currentTimeMillis()
                if (logBatch.length >= INSTALL_LOG_BATCH_MAX_CHARS || (now - lastEmitMs) >= INSTALL_LOG_THROTTLE_MS) {
                    emitEvent(emitter, "install_log", logBatch.toString())
                    logBatch.setLength(0)
                    lastEmitMs = now
                }
            }
            if (emitter != null && logBatch.isNotEmpty()) {
                emitEvent(emitter, "install_log", logBatch.toString())
                logBatch.setLength(0)
            }
        } finally {
            try {
                br.close()
            } catch (_: IOException) {
            }
        }
        val exitCode = proc.waitFor()
        watchdogFuture?.cancel(true)
        if (timedOut.get()) {
            throw IOException("pkg install timed out after ${timeoutMs / 1000L}s.")
        }
        if (exitCode != 0) {
            throw IOException("pkg install exited with code $exitCode")
        }
        if (!isRuntimeInstalled(ctx)) {
            throw IOException("llama-server binary not found after installation.")
        }
        val probeErr = probeRuntimeExecutable(ctx, 10_000)
        if (probeErr.isNotEmpty()) {
            throw IOException("llama-server linkage check failed: $probeErr")
        }
    }

    @JvmStatic
    internal fun persistInstalledBackend(filesDir: File, backend: String?, totalRamMb: Long): Boolean {
        val norm = backend?.trim()?.lowercase(Locale.US) ?: return false
        if (!LocalModelStore.isValidBackend(norm)) {
            return false
        }
        val patch = JSONObject()
        patch.put("backend", norm)
        LocalModelStore.updateSettings(filesDir, patch, totalRamMb)
        return true
    }

    @JvmStatic
    fun installRuntimeAsync(ctx: Context, backend: String?, emitter: EventEmitter?) {
        if (!INSTALLING.compareAndSet(false, true)) {
            emitEvent(emitter, "install_error", "Runtime installation is already in progress.")
            return
        }
        val normBackend = backend?.trim()?.lowercase(Locale.US) ?: "cpu"

        LIFECYCLE_EXECUTOR.execute {
            try {
                if (isProcessAlive()) {
                    emitEvent(emitter, "install_log", "Stopping running llama-server before install/upgrade...")
                    stopServer()
                }
                runPkgRuntimeInstall(ctx, normBackend, emitter, 0L)
                if (LocalModelStore.isValidBackend(normBackend)) {
                    val res = LocalModelStore.readDeviceResources(ctx)
                    persistInstalledBackend(ctx.filesDir, normBackend, res.totalRamMb)
                }
                LocalAcceleratorDetector.invalidateCache()
                if (isNpuBackend(normBackend)) {
                    val npuHw = LocalAcceleratorDetector.detectHardwareNpu()
                    val probe = LocalAcceleratorDetector.probeRuntimeDevices(ctx, forceRefresh = true)
                    val fb = resolveNpuFallbackBackend(probe)
                    emitEvent(
                        emitter,
                        "install_log",
                        LocalAcceleratorDetector.buildNpuStatusMessage(npuHw, probe, fb)
                    )
                }
                if ("error" == serverState && extractLinkerError(lastError).isNotEmpty()) {
                    lastError = ""
                    serverState = "stopped"
                }
                val done = JSONObject()
                done.put("type", "install_done")
                done.put("ok", true)
                done.put("backend", normBackend)
                done.put("binaryPath", getLlamaServerBinary(ctx).absolutePath)
                emitter?.onEvent(done)
            } catch (e: Exception) {
                emitEvent(emitter, "install_error", e.message ?: "Install failed")
            } finally {
                INSTALLING.set(false)
            }
        }
    }

    /**
     * Downloads and verifies the official Google AI Edge LiteRT-LM ARM64 native runtime +
     * Google Tensor / Qualcomm Hexagon / MediaTek NeuroPilot NPU runtime plugins asynchronously.
     */
    @JvmStatic
    fun installLiteRtRuntimeAsync(ctx: Context, emitter: EventEmitter?) {
        val appCtx = ctx.applicationContext ?: ctx
        LIFECYCLE_EXECUTOR.execute {
            try {
                if (isProcessAlive() && loadedEngine == LocalModelFormat.ENGINE_LITERT_LM) {
                    emitEvent(emitter, "litert_install_log", "Unloading active LiteRT-LM model before runtime update...")
                    stopServer()
                }
                LiteRtLmRuntimeStore.installRuntimeSync(appCtx, emitter)
            } catch (e: Exception) {
                emitEvent(emitter, "litert_install_error", e.message ?: "LiteRT-LM install failed")
            }
        }
    }

    /**
     * Ensures the requested local model is loaded and healthy on `127.0.0.1`.
     * Used by [CloudCodeHybridProxy] for lazy on-demand startup.
     */
    @JvmStatic
    fun ensureModelLoadedForRequest(ctx: Context?, modelId: String?, timeoutMs: Int): Boolean {
        if (ctx == null) {
            return false
        }
        var targetModelId = modelId?.trim() ?: ""
        if (targetModelId.isEmpty()) {
            val cfg = LocalModelStore.loadConfig(ctx)
            targetModelId = cfg.optString("activeModelId", "").trim()
        }
        if (targetModelId.isEmpty()) {
            return false
        }
        if (isProcessAlive() && targetModelId == loadedModelId) {
            if (getOtherInFlightRequestCount() > 0 ||
                probeHealth(activePort, PROBE_HEALTH_EXISTING_READ_TIMEOUT_MS)
            ) {
                lastActivityMs = System.currentTimeMillis()
                return true
            }
        }
        val res = startServerInternal(
            ctx, targetModelId, null, 0,
            if (timeoutMs > 0) timeoutMs else DEFAULT_START_TIMEOUT_MS, true
        )
        return res.optBoolean("ok", false)
    }

    @JvmStatic
    fun startServer(ctx: Context?, modelId: String?): JSONObject {
        return startServer(ctx, modelId, null, 0, DEFAULT_START_TIMEOUT_MS)
    }

    @JvmStatic
    fun startServer(ctx: Context?, modelId: String?, timeoutMs: Int): JSONObject {
        return startServer(ctx, modelId, null, 0, timeoutMs)
    }

    /**
     * Non-blocking asynchronous server startup for WebView/UI bridge calls.
     * Validates inputs synchronously without holding [SERVER_LOCK], returns immediately,
     * and emits `server_starting`, `server_started`, or `server_error` events.
     */
    @JvmStatic
    fun startServerAsync(
        ctx: Context?,
        modelId: String?,
        runtimeMode: String?,
        ctxOverride: Int,
        emitter: EventEmitter?
    ): JSONObject {
        val result = JSONObject()
        var acquiredStartSlot = false
        try {
            if (ctx == null) {
                result.put("ok", false)
                result.put("error", "Application context unavailable.")
                return result
            }
            if (STARTING.get() || "starting" == serverState) {
                result.put("ok", false)
                result.put("error", "Local LLM server startup is already in progress.")
                return result
            }

            val cfg = LocalModelStore.loadConfig(ctx)
            val targetId = if (!modelId.isNullOrBlank()) {
                modelId.trim()
            } else {
                cfg.optString("activeModelId", "").trim()
            }
            if (!LocalModelStore.isSafeModelId(targetId)) {
                result.put("ok", false)
                result.put("error", "No valid local model selected.")
                return result
            }

            val record = LocalModelStore.findDownloadedModel(ctx, targetId)
            if (record == null) {
                result.put("ok", false)
                result.put("error", "Model not found on disk: $targetId")
                return result
            }
            val format = LocalModelStore.resolveFormatForRecord(record)
            val modelFile = LocalModelStore.resolveModelFile(ctx, record)
            if (modelFile == null || !modelFile.isFile) {
                result.put("ok", false)
                result.put("error", "Model file not found on disk: $targetId")
                return result
            }
            if (format.isLiteRt) {
                if (!LiteRtLmRuntimeStore.isInstalled(ctx)) {
                    result.put("ok", false)
                    result.put("error", "LiteRT-LM runtime is not installed. Tap 'Install LiteRT-LM' in Local Models settings.")
                    return result
                }
            } else {
                if (!isRuntimeInstalled(ctx)) {
                    result.put("ok", false)
                    result.put("error", "llama-server is not installed. Install it from Local Models settings.")
                    return result
                }
            }
            if (!LocalModelStore.isValidModelHeader(modelFile, format)) {
                result.put("ok", false)
                result.put("error", "Model file is corrupted (invalid ${format.displayLabel} header): ${modelFile.name}")
                return result
            }

            val reqMode = normalizeRuntimeMode(runtimeMode)
            val targetBackend = if (reqMode.isEmpty()) {
                if (format.isLiteRt) {
                    normalizeRuntimeMode(cfg.optString("liteRtBackend", LocalModelStore.DEFAULT_LITERT_BACKEND))
                } else {
                    normalizeRuntimeMode(cfg.optString("backend", LocalModelStore.DEFAULT_BACKEND))
                }
            } else if (isSupportedRuntimeMode(reqMode)) {
                reqMode
            } else {
                result.put("ok", false)
                result.put("error", "Unsupported runtime mode: $reqMode")
                return result
            }

            val targetCtx = if (ctxOverride > 0) {
                clampContextSize(ctxOverride)
            } else {
                clampContextSize(cfg.optInt("contextSize", 8192))
            }
            val port = cfg.optInt("port", LocalModelStore.DEFAULT_PORT)
            val threads = cfg.optInt("threads", LocalModelStore.defaultThreads())
            val kvQuant = cfg.optString("kvCacheQuant", LocalModelStore.DEFAULT_KV_CACHE_QUANT)
            val reasoningBudget = clampReasoningBudget(
                cfg.optInt("reasoningBudget", LocalModelStore.DEFAULT_REASONING_BUDGET)
            )

            val ctxMatches = (effectiveContextSize == targetCtx) ||
                (requestedContextSize > 0 && requestedContextSize == targetCtx)
            val paramsMatch = (loadedThreads == threads) &&
                kvQuant.equals(loadedKvQuant, ignoreCase = true) &&
                (loadedReasoningBudget == reasoningBudget)
            if (isProcessAlive() &&
                "running" == serverState &&
                targetId == loadedModelId &&
                isBackendCompatibleWithRunning(targetBackend, loadedBackend, requestedBackendLoaded) &&
                port == activePort &&
                ctxMatches &&
                paramsMatch
            ) {
                if (targetBackend == loadedBackend && requestedBackendLoaded != targetBackend) {
                    requestedBackendLoaded = targetBackend
                    loadedNpuActive = isNpuBackend(loadedBackend)
                    lastFallbackReason = ""
                }
                lastActivityMs = System.currentTimeMillis()
                result.put("ok", true)
                result.put("alreadyRunning", true)
                result.put("status", getStatusJsonObject())
                return result
            }

            if (!STARTING.compareAndSet(false, true)) {
                result.put("ok", false)
                result.put("error", "Local LLM server startup is already in progress.")
                return result
            }
            acquiredStartSlot = true
            if ("starting" == serverState) {
                STARTING.set(false)
                acquiredStartSlot = false
                result.put("ok", false)
                result.put("error", "Local LLM server startup is already in progress.")
                return result
            }
            serverState = "starting"
            lastError = ""

            val appCtx = ctx.applicationContext ?: ctx
            LIFECYCLE_EXECUTOR.execute {
                try {
                    if (emitter != null) {
                        try {
                            val ev = JSONObject()
                            ev.put("type", "server_starting")
                            ev.put("modelId", targetId)
                            ev.put("runtimeMode", targetBackend)
                            emitter.onEvent(ev)
                        } catch (_: Exception) {
                        }
                    }

                    val startRes = startServer(
                        appCtx, targetId, targetBackend, targetCtx, DEFAULT_START_TIMEOUT_MS
                    )
                    if (emitter != null) {
                        try {
                            val ev = JSONObject()
                            if (startRes.optBoolean("ok", false)) {
                                ev.put("type", "server_started")
                                ev.put("ok", true)
                                ev.put("modelId", targetId)
                                ev.put("status", getStatusJsonObject())
                            } else {
                                ev.put("type", "server_error")
                                ev.put("ok", false)
                                ev.put("modelId", targetId)
                                ev.put("error", startRes.optString("error", "Failed to start llama-server"))
                            }
                            emitter.onEvent(ev)
                        } catch (_: Exception) {
                        }
                    }
                } catch (tErr: Throwable) {
                    serverState = "error"
                    lastError = tErr.message ?: "Failed to start llama-server"
                    if (emitter != null) {
                        try {
                            val ev = JSONObject()
                            ev.put("type", "server_error")
                            ev.put("ok", false)
                            ev.put("modelId", targetId)
                            ev.put("error", lastError)
                            emitter.onEvent(ev)
                        } catch (_: Exception) {
                        }
                    }
                } finally {
                    STARTING.set(false)
                }
            }
            acquiredStartSlot = false

            result.put("ok", true)
            result.put("starting", true)
            result.put("modelId", targetId)
            return result
        } catch (e: Exception) {
            if (acquiredStartSlot) {
                serverState = "error"
                STARTING.set(false)
            }
            try {
                result.put("ok", false)
                result.put("error", e.message ?: "Failed to start llama-server")
            } catch (_: Exception) {
            }
            return result
        }
    }

    @JvmStatic
    fun startServer(
        ctx: Context?,
        modelId: String?,
        runtimeMode: String?,
        ctxOverride: Int,
        timeoutMs: Int
    ): JSONObject {
        return startServerInternal(ctx, modelId, runtimeMode, ctxOverride, timeoutMs, false)
    }

    private fun startServerInternal(
        ctx: Context?,
        modelId: String?,
        runtimeMode: String?,
        ctxOverride: Int,
        timeoutMs: Int,
        reuseMatchingLoadedModel: Boolean
    ): JSONObject {
        val result = JSONObject()
        synchronized(SERVER_LOCK) {
            try {
                if (ctx == null) {
                    lastError = "Application context unavailable."
                    serverState = "error"
                    result.put("ok", false)
                    result.put("error", lastError)
                    return result
                }
                val cfg = LocalModelStore.loadConfig(ctx)
                val targetId = if (!modelId.isNullOrBlank()) {
                    modelId.trim()
                } else {
                    cfg.optString("activeModelId", "").trim()
                }
                if (!LocalModelStore.isSafeModelId(targetId)) {
                    throw IllegalArgumentException("No valid local model selected.")
                }
                val record = LocalModelStore.findDownloadedModel(ctx, targetId)
                    ?: throw IOException("Model not found on disk: $targetId")
                val format = LocalModelStore.resolveFormatForRecord(record)
                val modelFile = LocalModelStore.resolveModelFile(ctx, record)
                    ?: throw IOException("Model file not found on disk: $targetId")
                if (format.isLiteRt) {
                    if (!LiteRtLmRuntimeStore.isInstalled(ctx)) {
                        lastError = "LiteRT-LM runtime is not installed. Tap 'Install LiteRT-LM' in Local Models settings."
                        serverState = "error"
                        result.put("ok", false)
                        result.put("error", lastError)
                        return result
                    }
                } else if (!isRuntimeInstalled(ctx)) {
                    lastError = "llama-server is not installed. Install it from Local Models settings."
                    serverState = "error"
                    result.put("ok", false)
                    result.put("error", lastError)
                    return result
                }
                if (!LocalModelStore.isValidModelHeader(modelFile, format)) {
                    throw IOException("Model file is corrupted (invalid ${format.displayLabel} header): ${modelFile.name}")
                }
                // keep reference to record check clear
                if (record.length() < 0) {
                    throw IOException("Model record invalid: $targetId")
                }

                val port = cfg.optInt("port", LocalModelStore.DEFAULT_PORT)
                var ctxSize = if (ctxOverride > 0) {
                    clampContextSize(ctxOverride)
                } else {
                    clampContextSize(cfg.optInt("contextSize", 8192))
                }
                val threads = cfg.optInt("threads", LocalModelStore.defaultThreads())
                val kvQuant = cfg.optString("kvCacheQuant", LocalModelStore.DEFAULT_KV_CACHE_QUANT)
                val reasoningBudget = clampReasoningBudget(
                    cfg.optInt("reasoningBudget", LocalModelStore.DEFAULT_REASONING_BUDGET)
                )
                val reqMode = normalizeRuntimeMode(runtimeMode)
                val requestedBackend = if (reqMode.isEmpty()) {
                    if (format.isLiteRt) {
                        cfg.optString("liteRtBackend", LocalModelStore.DEFAULT_LITERT_BACKEND)
                    } else {
                        cfg.optString("backend", LocalModelStore.DEFAULT_BACKEND)
                    }
                } else if (isSupportedRuntimeMode(reqMode)) {
                    reqMode
                } else {
                    throw IllegalArgumentException("Unsupported runtime mode: $reqMode")
                }
                idleTimeoutSecCached = cfg.optInt("idleTimeoutSec", LocalModelStore.DEFAULT_IDLE_TIMEOUT_SEC)

                val alive = isProcessAlive()
                val otherInFlight = getOtherInFlightRequestCount()
                val ctxMatches = (effectiveContextSize == ctxSize) ||
                    (requestedContextSize > 0 && requestedContextSize == ctxSize)
                val launchParamsMatch = (loadedThreads == threads) &&
                    kvQuant.equals(loadedKvQuant, ignoreCase = true) &&
                    (loadedReasoningBudget == reasoningBudget)
                val healthOk = alive && (otherInFlight > 0 || probeHealth(port, PROBE_HEALTH_EXISTING_READ_TIMEOUT_MS))

                if (shouldReuseRunningServer(
                        alive, targetId, loadedModelId, requestedBackend, loadedBackend, requestedBackendLoaded,
                        port, activePort, ctxMatches, launchParamsMatch, otherInFlight, healthOk, reuseMatchingLoadedModel
                    )
                ) {
                    if (!reuseMatchingLoadedModel && requestedBackend == loadedBackend && requestedBackendLoaded != requestedBackend) {
                        requestedBackendLoaded = requestedBackend
                        loadedNpuActive = isNpuBackend(loadedBackend)
                        lastFallbackReason = ""
                    }
                    serverState = "running"
                    lastActivityMs = System.currentTimeMillis()
                    result.put("ok", true)
                    result.put("alreadyRunning", true)
                    result.put("modelId", targetId)
                    result.put("port", port)
                    result.put("effectiveContextSize", effectiveContextSize)
                    result.put("status", getStatusJsonObject())
                    return result
                }

                // NEVER kill an alive server while OTHER inference requests are in-flight!
                if (alive && otherInFlight > 0) {
                    serverState = "running"
                    result.put("ok", false)
                    result.put("busy", true)
                    result.put("error", "Local LLM server is busy serving an active inference request.")
                    return result
                }

                // Stop any idle previous server before measuring live available RAM so its RSS is reclaimed.
                if (alive) {
                    stopServerLocked()
                    try {
                        Thread.sleep(150L)
                    } catch (_: InterruptedException) {
                        Thread.currentThread().interrupt()
                    }
                } else {
                    stopServerLocked()
                }

                // Pre-flight RAM & KV-cache guard (single-pass /proc/meminfo read)
                val procMem = LocalModelStore.readProcMemInfoSnapshot()
                val devRes = LocalModelStore.readDeviceResources(ctx, procMem)
                val swapFreeMb = procMem.swapFreeMb
                val originalRequestedCtx = ctxSize
                val preflight = evaluateMemoryPreflight(
                    modelFile.length(), ctxSize, kvQuant,
                    devRes.totalRamMb, devRes.availRamMb, swapFreeMb
                )
                if (!preflight.ok) {
                    lastError = preflight.error
                    lastPreflightWarning = ""
                    serverState = "error"
                    safeLogW("Pre-flight RAM guard blocked launch: ${preflight.error}")
                    result.put("ok", false)
                    result.put("memoryGuardBlocked", true)
                    result.put("estimatedRamMb", preflight.estimatedRamMb)
                    result.put("safeBudgetMb", preflight.safeBudgetMb)
                    result.put("error", lastError)
                    return result
                }
                ctxSize = preflight.resolvedCtxSize
                lastPreflightWarning = preflight.warning
                if (preflight.clamped) {
                    safeLogW(preflight.warning)
                }

                serverState = "starting"
                lastError = ""
                activePort = port

                if (format.isLiteRt) {
                    appendDiagnosticLog(
                        ctx,
                        "Loading LiteRT-LM model=$targetId (${format.id}) requestedBackend=$requestedBackend ctx=$ctxSize file=${modelFile.name}"
                    )
                    val loadRes = LiteRtLmEngineHost.loadModel(
                        ctx = ctx,
                        modelId = targetId,
                        modelFile = modelFile,
                        format = format,
                        requestedBackend = requestedBackend,
                        contextSize = ctxSize,
                        threads = threads,
                        reasoningBudget = reasoningBudget
                    )
                    if (!loadRes.ok) {
                        stopServerLocked()
                        serverState = "error"
                        lastError = loadRes.error.ifBlank { "LiteRT-LM failed to initialize model." }
                        appendDiagnosticLog(ctx, "LiteRT-LM load failed: $lastError")
                        result.put("ok", false)
                        result.put("error", lastError)
                        return result
                    }

                    val httpServer = LiteRtLmHttpServer(
                        port = port,
                        modelIdProvider = { targetId },
                        contextSizeProvider = {
                            if (effectiveContextSize > 0) effectiveContextSize else loadRes.effectiveContextSize
                        },
                        reasoningBudgetProvider = { loadedReasoningBudget }
                    )
                    try {
                        httpServer.start()
                    } catch (bindErr: Exception) {
                        LiteRtLmEngineHost.unloadModel()
                        serverState = "error"
                        lastError = "Failed to bind local LiteRT-LM HTTP bridge on 127.0.0.1:$port: ${bindErr.message}"
                        appendDiagnosticLog(ctx, lastError)
                        result.put("ok", false)
                        result.put("error", lastError)
                        return result
                    }
                    liteRtHttpServer = httpServer

                    val healthy = probeHealth(port, 3_000)
                    if (!healthy) {
                        stopServerLocked()
                        serverState = "error"
                        lastError = "LiteRT-LM loopback HTTP bridge did not pass /health on port $port"
                        result.put("ok", false)
                        result.put("error", lastError)
                        return result
                    }

                    loadedModelId = targetId
                    loadedEngine = LocalModelFormat.ENGINE_LITERT_LM
                    loadedFormat = format.id
                    loadedBackend = loadRes.effectiveBackend
                    requestedBackendLoaded = loadRes.requestedBackend
                    loadedDeviceId = loadRes.deviceLabel
                    loadedNpuActive = loadRes.npuActive
                    loadedNpuName = loadRes.npuName
                    lastFallbackReason = loadRes.fallbackReason
                    loadedThreads = threads
                    loadedKvQuant = kvQuant
                    loadedReasoningBudget = reasoningBudget
                    requestedContextSize = originalRequestedCtx
                    effectiveContextSize = loadRes.effectiveContextSize
                    serverState = "running"
                    startedAtMs = System.currentTimeMillis()
                    lastActivityMs = startedAtMs

                    appendDiagnosticLog(
                        ctx,
                        "LiteRT-LM ready: model=$targetId backend=${loadRes.effectiveBackend} device=${loadRes.deviceLabel} " +
                            "npuActive=${loadRes.npuActive} ctx=${loadRes.effectiveContextSize}" +
                            if (loadRes.fallbackReason.isNotEmpty()) " (${loadRes.fallbackReason})" else ""
                    )

                    val patch = JSONObject()
                    patch.put("activeModelId", targetId)
                    LocalModelStore.updateSettings(ctx, patch)

                    ensureIdleWatcherStarted()
                    syncAiProfile(ctx)

                    result.put("ok", true)
                    result.put("modelId", targetId)
                    result.put("engine", LocalModelFormat.ENGINE_LITERT_LM)
                    result.put("format", format.id)
                    result.put("requestedBackend", loadRes.requestedBackend)
                    result.put("backend", loadRes.effectiveBackend)
                    result.put("activeDevice", loadRes.deviceLabel)
                    result.put("npuActive", loadRes.npuActive)
                    result.put("npuName", loadRes.npuName)
                    result.put("fallbackUsed", loadRes.effectiveBackend != loadRes.requestedBackend)
                    if (loadRes.fallbackReason.isNotEmpty()) {
                        result.put("fallbackReason", loadRes.fallbackReason)
                    }
                    result.put("port", port)
                    result.put("effectiveContextSize", effectiveContextSize)
                    result.put("contextClamped", preflight.clamped)
                    if (lastPreflightWarning.isNotEmpty()) {
                        result.put("warning", lastPreflightWarning)
                    }
                    result.put("fallbackToCpu", (isGpuBackend(requestedBackend) || isNpuBackend(requestedBackend)) && "cpu" == loadRes.effectiveBackend)
                    result.put("status", getStatusJsonObject())
                    return result
                }

                val npuHw = LocalAcceleratorDetector.detectHardwareNpu()
                val deviceProbe = LocalAcceleratorDetector.probeRuntimeDevices(ctx, forceRefresh = true)
                val launchPlan = resolveBackendLaunchPlan(requestedBackend, npuHw, deviceProbe)
                var usedBackend = launchPlan.effectiveBackend
                var usedDeviceId = launchPlan.deviceArg
                var usedNpuActive = launchPlan.npuActive
                var usedFallbackReason = launchPlan.fallbackReason

                if (launchPlan.fallbackUsed && launchPlan.fallbackReason.isNotEmpty()) {
                    safeLogW(launchPlan.fallbackReason)
                    appendDiagnosticLog(ctx, launchPlan.fallbackReason)
                } else if (launchPlan.npuActive) {
                    val npuMsg = "Starting llama-server on NPU (${launchPlan.npuName}) using device=${launchPlan.deviceArg}"
                    safeLogI(npuMsg)
                    appendDiagnosticLog(ctx, npuMsg)
                }

                var started = launchAndWaitHealthyLocked(
                    ctx, modelFile, targetId, port, ctxSize, threads, kvQuant,
                    usedBackend, reasoningBudget, timeoutMs, usedDeviceId, launchPlan.extraEnv
                )

                if (!started && extractLinkerError(lastError).isNotEmpty()) {
                    val originalLinkerErr = extractLinkerError(lastError)
                    if (INSTALLING.compareAndSet(false, true)) {
                        try {
                            safeLogW("Detected llama-server linker failure; attempting automatic pkg runtime repair...")
                            stopServerLocked()
                            runPkgRuntimeInstall(ctx, usedBackend, null, 120_000L)
                            LocalAcceleratorDetector.invalidateCache()
                            lastError = ""
                            started = launchAndWaitHealthyLocked(
                                ctx, modelFile, targetId, port, ctxSize, threads, kvQuant,
                                usedBackend, reasoningBudget, timeoutMs, usedDeviceId, launchPlan.extraEnv
                            )
                        } catch (repairErr: Exception) {
                            safeLogW("Automatic llama-server runtime repair failed: ${repairErr.message}")
                            lastError = "llama-server missing shared library ($originalLinkerErr). " +
                                "Connect to the internet and tap Repair / Update Runtime in Local."
                        } finally {
                            INSTALLING.set(false)
                        }
                    }
                }

                if (!started && extractLinkerError(lastError).isEmpty() && isNpuBackend(usedBackend)) {
                    val secondaryBackend = resolveNpuFallbackBackend(deviceProbe)
                    val secondaryDevice = when (secondaryBackend) {
                        "vulkan" -> deviceProbe.preferredVulkanDevice?.id ?: ""
                        "opencl" -> deviceProbe.preferredOpenClDevice?.id ?: ""
                        else -> ""
                    }
                    val npuFailMsg = "NPU (${launchPlan.npuName}) failed to start on ${usedDeviceId.ifEmpty { "npu" }} -> falling back to ${secondaryBackend.uppercase(Locale.US)}"
                    safeLogW(npuFailMsg)
                    appendDiagnosticLog(ctx, npuFailMsg)
                    stopServerLocked()
                    usedBackend = secondaryBackend
                    usedDeviceId = secondaryDevice
                    usedNpuActive = false
                    usedFallbackReason = npuFailMsg
                    started = launchAndWaitHealthyLocked(
                        ctx, modelFile, targetId, port, ctxSize, threads, kvQuant,
                        usedBackend, reasoningBudget, timeoutMs, usedDeviceId, emptyMap()
                    )
                }

                if (!started && extractLinkerError(lastError).isEmpty() && isGpuBackend(usedBackend)) {
                    val gpuFailMsg = if (isNpuBackend(requestedBackend)) {
                        "NPU (${launchPlan.npuName}) fallback to ${usedBackend.uppercase(Locale.US)} failed -> falling back to CPU"
                    } else {
                        "${usedBackend.uppercase(Locale.US)} backend failed to start -> falling back to CPU"
                    }
                    safeLogW(gpuFailMsg)
                    appendDiagnosticLog(ctx, gpuFailMsg)
                    stopServerLocked()
                    usedBackend = "cpu"
                    usedDeviceId = ""
                    usedNpuActive = false
                    usedFallbackReason = gpuFailMsg
                    started = launchAndWaitHealthyLocked(
                        ctx, modelFile, targetId, port, ctxSize, threads, kvQuant,
                        "cpu", reasoningBudget, timeoutMs, "", emptyMap()
                    )
                }

                if (!started) {
                    stopServerLocked()
                    serverState = "error"
                    if (lastError.isEmpty()) {
                        lastError = "llama-server failed to become healthy within timeout."
                    }
                    result.put("ok", false)
                    result.put("error", lastError)
                    return result
                }

                loadedModelId = targetId
                loadedEngine = LocalModelFormat.ENGINE_LLAMA_CPP
                loadedFormat = format.id
                loadedBackend = usedBackend
                requestedBackendLoaded = requestedBackend
                loadedDeviceId = usedDeviceId
                loadedNpuActive = usedNpuActive
                loadedNpuName = launchPlan.npuName
                lastFallbackReason = usedFallbackReason
                loadedThreads = threads
                loadedKvQuant = kvQuant
                loadedReasoningBudget = reasoningBudget
                val probedCtx = readEffectiveContextFromProps(port)
                requestedContextSize = originalRequestedCtx
                effectiveContextSize = if (probedCtx > 0) probedCtx else ctxSize
                serverState = "running"
                startedAtMs = System.currentTimeMillis()
                lastActivityMs = startedAtMs

                // Persist active model choice
                val patch = JSONObject()
                patch.put("activeModelId", targetId)
                LocalModelStore.updateSettings(ctx, patch)

                ensureIdleWatcherStarted()
                syncAiProfile(ctx)

                result.put("ok", true)
                result.put("modelId", targetId)
                result.put("engine", LocalModelFormat.ENGINE_LLAMA_CPP)
                result.put("format", format.id)
                result.put("requestedBackend", requestedBackend)
                result.put("backend", usedBackend)
                result.put("activeDevice", usedDeviceId)
                result.put("npuActive", usedNpuActive)
                result.put("npuName", launchPlan.npuName)
                result.put("fallbackUsed", usedBackend != requestedBackend)
                if (usedFallbackReason.isNotEmpty()) {
                    result.put("fallbackReason", usedFallbackReason)
                }
                result.put("port", port)
                result.put("effectiveContextSize", effectiveContextSize)
                result.put("contextClamped", preflight.clamped)
                if (lastPreflightWarning.isNotEmpty()) {
                    result.put("warning", lastPreflightWarning)
                }
                result.put("fallbackToCpu", (isGpuBackend(requestedBackend) || isNpuBackend(requestedBackend)) && "cpu" == usedBackend)
                result.put("status", getStatusJsonObject())
                return result
            } catch (e: Exception) {
                stopServerLocked()
                lastError = e.message ?: "Failed to start llama-server"
                serverState = "error"
                try {
                    result.put("ok", false)
                    result.put("error", lastError)
                } catch (_: Exception) {
                }
                return result
            }
        }
    }

    private fun appendDiagnosticLog(ctx: Context, message: String) {
        if (message.isBlank()) return
        try {
            val logFile = getLogFile(ctx)
            rotateLogIfNeeded(logFile)
            FileOutputStream(logFile, true).use { fos ->
                fos.write(("[LocalLlmManager] $message\n").toByteArray(StandardCharsets.UTF_8))
                fos.flush()
            }
        } catch (_: Throwable) {
        }
    }

    @Throws(IOException::class)
    private fun launchAndWaitHealthyLocked(
        ctx: Context,
        modelFile: File,
        modelId: String,
        port: Int,
        ctxSize: Int,
        threads: Int,
        kvQuant: String,
        backend: String,
        reasoningBudget: Int,
        timeoutMs: Int,
        deviceId: String = "",
        extraEnv: Map<String, String> = emptyMap()
    ): Boolean {
        val prefixDir = getPrefixDir(ctx)
        val binary = getLlamaServerBinary(ctx)
        val cmd = buildServerCommand(
            binary.absolutePath,
            port,
            modelFile.absolutePath,
            modelId,
            ctxSize,
            threads,
            kvQuant,
            backend,
            reasoningBudget,
            deviceId
        )

        val logFile = getLogFile(ctx)
        rotateLogIfNeeded(logFile)
        val logOffsetBefore = if (logFile.isFile) logFile.length() else 0L

        val pb = ProcessBuilder(cmd)
        val env = pb.environment()
        env["HOME"] = ctx.filesDir.absolutePath
        env["PREFIX"] = prefixDir.absolutePath
        env["LD_LIBRARY_PATH"] = File(prefixDir, "lib").absolutePath
        for ((k, v) in extraEnv) {
            env[k] = v
        }
        pb.directory(ctx.filesDir)
        pb.redirectErrorStream(true)
        pb.redirectOutput(ProcessBuilder.Redirect.appendTo(logFile))

        if (probeHealth(port, 400)) {
            lastError = "Port $port is already occupied by another server process."
            return false
        }

        val proc = pb.start()
        serverProcess = proc

        val deadline = System.currentTimeMillis() + maxOf(5_000, timeoutMs)
        while (System.currentTimeMillis() < deadline) {
            if (!isAlive(proc)) {
                var exitCode = -1
                try {
                    exitCode = proc.exitValue()
                } catch (_: Exception) {
                }
                val runLog = readLogFromOffset(logFile, logOffsetBefore, 8192)
                val linkerErr = extractLinkerError(runLog)
                lastError = if (linkerErr.isNotEmpty()) {
                    "llama-server linker error: $linkerErr"
                } else {
                    "llama-server exited with code $exitCode (backend=$backend). Check logs/llama-server.log."
                }
                return false
            }
            if (probeHealth(port) && isAlive(proc)) {
                return true
            }
            try {
                Thread.sleep(300L)
            } catch (_: InterruptedException) {
                Thread.currentThread().interrupt()
                lastError = "Interrupted while waiting for llama-server startup."
                return false
            }
        }
        lastError = "Timed out waiting for llama-server /health on port $port"
        return false
    }

    @JvmStatic
    fun stopServer() {
        synchronized(SERVER_LOCK) {
            stopServerLocked()
            serverState = "stopped"
            lastError = ""
        }
    }

    /**
     * Stops `llama-server` only if no inference requests are currently in flight.
     */
    @JvmStatic
    fun stopServerIfIdle(): Boolean {
        synchronized(SERVER_LOCK) {
            if (!isProcessAlive() || IN_FLIGHT_REQUESTS.get() > 0) {
                return false
            }
            stopServerLocked()
            serverState = "stopped"
            return true
        }
    }

    /**
     * Sheds `llama-server` memory asynchronously under Android memory pressure
     * (`ComponentCallbacks2.TRIM_MEMORY_*`) to prevent `lmkd` from killing `com.paragrav`.
     */
    @JvmStatic
    fun trimMemoryAsync(level: Int) {
        if (!isProcessAlive()) {
            return
        }
        // TRIM_MEMORY_COMPLETE = 80, TRIM_MEMORY_MODERATE = 60, TRIM_MEMORY_RUNNING_CRITICAL = 15
        val forceStop = level >= ComponentCallbacks2.TRIM_MEMORY_COMPLETE
        val stopIfIdle = level == ComponentCallbacks2.TRIM_MEMORY_RUNNING_CRITICAL ||
            level >= ComponentCallbacks2.TRIM_MEMORY_MODERATE
        if (!forceStop && !stopIfIdle) {
            return
        }
        if (!forceStop && IN_FLIGHT_REQUESTS.get() > 0) {
            return
        }
        if (!TRIM_STOPPING.compareAndSet(false, true)) {
            return
        }
        TRIM_EXECUTOR.execute {
            try {
                if (forceStop) {
                    safeLogW("onTrimMemory($level): force-stopping llama-server to avoid LMK SIGKILL")
                    stopServer()
                } else if (stopServerIfIdle()) {
                    safeLogI("onTrimMemory($level): unloaded idle llama-server under memory pressure")
                }
            } catch (_: Throwable) {
            } finally {
                TRIM_STOPPING.set(false)
            }
        }
    }

    /**
     * Force-stops `llama-server` asynchronously on `onLowMemory()`.
     */
    @JvmStatic
    fun onLowMemoryAsync() {
        trimMemoryAsync(ComponentCallbacks2.TRIM_MEMORY_COMPLETE)
    }

    private fun stopServerLocked() {
        val proc = serverProcess
        serverProcess = null
        if (proc != null) {
            try {
                proc.destroy()
                if (!waitForCompat(proc, 3_000L)) {
                    destroyForciblyCompat(proc)
                    waitForCompat(proc, 2_000L)
                }
            } catch (_: Throwable) {
                destroyForciblyCompat(proc)
                try {
                    waitForCompat(proc, 2_000L)
                } catch (_: Throwable) {
                }
            }
        }
        val http = liteRtHttpServer
        liteRtHttpServer = null
        if (http != null || LiteRtLmEngineHost.isEngineLoaded() || loadedEngine == "litert-lm") {
            // Cancel active inference and close client sockets to unblock SSE writes BEFORE
            // unloading the native engine (without interrupting the JNI worker thread via shutdownNow).
            try {
                LiteRtLmEngineHost.cancelActiveInference()
            } catch (_: Throwable) {
            }
            try {
                http?.closeActiveClients()
            } catch (_: Throwable) {
            }
            try {
                LiteRtLmEngineHost.unloadModel()
            } catch (_: Throwable) {
            }
        }
        if (http != null) {
            try {
                http.stop()
            } catch (_: Throwable) {
            }
        }
        loadedModelId = ""
        loadedEngine = ""
        loadedFormat = ""
        loadedBackend = ""
        requestedBackendLoaded = ""
        loadedDeviceId = ""
        loadedNpuActive = false
        loadedNpuName = ""
        lastFallbackReason = ""
        effectiveContextSize = 0
        requestedContextSize = 0
        loadedThreads = 0
        loadedKvQuant = ""
        if ("error" != serverState) {
            serverState = "stopped"
        }
    }

    private fun isProcessAlive(): Boolean {
        val proc = serverProcess
        if (proc != null && isAlive(proc)) {
            return true
        }
        val http = liteRtHttpServer
        return http != null && http.isRunning() && LiteRtLmEngineHost.isEngineLoaded()
    }

    private fun isAlive(proc: Process): Boolean {
        return try {
            proc.isAlive
        } catch (_: Throwable) {
            try {
                proc.exitValue()
                false
            } catch (_: IllegalThreadStateException) {
                true
            }
        }
    }

    @Throws(InterruptedException::class)
    private fun waitForCompat(proc: Process, timeoutMs: Long): Boolean {
        if (Build.VERSION.SDK_INT == 0 || Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            try {
                return proc.waitFor(timeoutMs, TimeUnit.MILLISECONDS)
            } catch (_: NoSuchMethodError) {
            }
        }
        val deadline = System.currentTimeMillis() + timeoutMs
        while (System.currentTimeMillis() < deadline) {
            if (!isAlive(proc)) return true
            Thread.sleep(50L)
        }
        return !isAlive(proc)
    }

    private fun destroyForciblyCompat(proc: Process) {
        if (Build.VERSION.SDK_INT == 0 || Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            try {
                proc.destroyForcibly()
                return
            } catch (_: Throwable) {
            }
        }
        try {
            proc.destroy()
        } catch (_: Throwable) {
        }
    }

    private fun rotateLogIfNeeded(logFile: File) {
        try {
            if (logFile.isFile && logFile.length() > MAX_LOG_BYTES) {
                val prev = File(logFile.absolutePath + ".1")
                if (prev.exists()) {
                    prev.delete()
                }
                logFile.renameTo(prev)
            }
        } catch (_: Throwable) {
        }
    }

    private fun probeHealth(port: Int, readTimeoutMs: Int = PROBE_HEALTH_STARTUP_READ_TIMEOUT_MS): Boolean {
        var conn: HttpURLConnection? = null
        return try {
            conn = URL("http://127.0.0.1:$port/health").openConnection() as HttpURLConnection
            conn.requestMethod = "GET"
            conn.connectTimeout = 1_000
            conn.readTimeout = maxOf(1_000, readTimeoutMs)
            val code = conn.responseCode
            code in 200..299
        } catch (_: Exception) {
            false
        } finally {
            conn?.disconnect()
        }
    }

    private fun readEffectiveContextFromProps(port: Int): Int {
        var conn: HttpURLConnection? = null
        var input: InputStream? = null
        return try {
            conn = URL("http://127.0.0.1:$port/props").openConnection() as HttpURLConnection
            conn.requestMethod = "GET"
            conn.connectTimeout = 1_500
            conn.readTimeout = 2_000
            if (conn.responseCode != 200) {
                return 0
            }
            input = conn.inputStream
            parseEffectiveContextFromStream(input)
        } catch (_: Exception) {
            0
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

    @JvmStatic
    internal fun parseEffectiveContextFromStream(input: InputStream?): Int {
        if (input == null) {
            return 0
        }
        return try {
            val bos = ByteArrayOutputStream()
            val buf = ByteArray(4096)
            var total = 0
            while (true) {
                val n = input.read(buf)
                if (n == -1) break
                total += n
                if (total > MAX_PROPS_RESPONSE_BYTES) {
                    return 0
                }
                bos.write(buf, 0, n)
            }
            val props = JSONObject(String(bos.toByteArray(), StandardCharsets.UTF_8))
            val gen = props.optJSONObject("default_generation_settings")
            if (gen != null && gen.optInt("n_ctx", 0) > 0) {
                return gen.optInt("n_ctx", 0)
            }
            props.optInt("n_ctx", 0)
        } catch (_: Exception) {
            0
        }
    }

    private fun ensureIdleWatcherStarted() {
        val cur = idleWatcherThread
        if (cur != null && cur.isAlive) {
            return
        }
        val watcher = Thread({
            while (true) {
                try {
                    Thread.sleep(IDLE_CHECK_INTERVAL_MS)
                } catch (_: InterruptedException) {
                    return@Thread
                }
                synchronized(SERVER_LOCK) {
                    if (!isProcessAlive()) {
                        return@Thread
                    }
                    if (shouldUnloadForIdle(
                            System.currentTimeMillis(),
                            lastActivityMs,
                            idleTimeoutSecCached,
                            IN_FLIGHT_REQUESTS.get()
                        )
                    ) {
                        safeLogI("Unloading idle llama-server after ${idleTimeoutSecCached}s")
                        stopServerLocked()
                        serverState = "stopped"
                        return@Thread
                    }
                }
            }
        }, "AgyLlamaIdleWatcher")
        watcher.isDaemon = true
        idleWatcherThread = watcher
        watcher.start()
    }

    /**
     * Synchronizes the managed `local-huggingface` profile inside [AiModelManager].
     */
    @JvmStatic
    fun syncAiProfile(ctx: Context?): Boolean {
        if (ctx == null) {
            return false
        }
        return try {
            val localCfg = LocalModelStore.loadConfig(ctx)
            val downloaded = LocalModelStore.getDownloadedModels(ctx)
            val ctxSize = if (effectiveContextSize > 0) {
                effectiveContextSize
            } else {
                localCfg.optInt("contextSize", 8192)
            }
            val saved = AiModelManager.updateConfigLocked(ctx) { existingCfg ->
                buildProfileConfig(existingCfg, localCfg, downloaded, ctxSize)
            }
            if (saved) {
                try {
                    if (CloudCodeHybridProxy.applyHybridTransitionOrNeedsRestart(ctx)) {
                        CoreServerService.restartCore(ctx)
                    }
                } catch (_: Throwable) {
                }
            }
            saved
        } catch (e: Exception) {
            safeLogE("Failed to sync local-huggingface AI profile (${e.javaClass.simpleName})")
            false
        }
    }

    /**
     * Pure helper that upserts or removes `local-huggingface` in the provided AiModelManager config JSON.
     */
    @JvmStatic
    internal fun buildProfileConfig(
        existingCfg: JSONObject?,
        localCfg: JSONObject?,
        downloadedModels: JSONArray?,
        ctxSize: Int
    ): JSONObject {
        return try {
            val cfg = if (existingCfg != null) JSONObject(existingCfg.toString()) else JSONObject()
            val oldProfiles = cfg.optJSONArray("profiles")
            val newProfiles = JSONArray()
            var hadLocalProfile = false
            if (oldProfiles != null) {
                for (i in 0 until oldProfiles.length()) {
                    val p = oldProfiles.optJSONObject(i) ?: continue
                    if (LOCAL_PROFILE_ID == p.optString("id", "")) {
                        hadLocalProfile = true
                    } else {
                        newProfiles.put(p)
                    }
                }
            }

            val modelsArr = JSONArray()
            val safeCtx = if (ctxSize > 0) clampContextSize(ctxSize) else 8192
            val maxOutputTokens = minOf(4096, maxOf(512, safeCtx / 2))
            if (downloadedModels != null && downloadedModels.length() > 0) {
                for (i in 0 until downloadedModels.length()) {
                    val m = downloadedModels.optJSONObject(i) ?: continue
                    val mid = m.optString("id", m.optString("modelId", "")).trim()
                    if (mid.isEmpty()) {
                        continue
                    }
                    var disp = m.optString("displayName", "").trim()
                    if (disp.isEmpty()) {
                        disp = mid
                    }
                    val modelObj = JSONObject()
                    modelObj.put("modelId", mid)
                    modelObj.put("displayName", disp)
                    modelObj.put("enabled", true)
                    modelObj.put("maxTokens", safeCtx)
                    modelObj.put("maxOutputTokens", maxOutputTokens)
                    modelObj.put("supportsThinking", m.optBoolean("supportsThinking", false))
                    modelObj.put("supportsImages", m.optBoolean("supportsImages", false))
                    modelObj.put("supportedEfforts", JSONArray())
                    modelsArr.put(modelObj)
                }
            }

            if (modelsArr.length() > 0) {
                var hasOtherUsable = false
                val probeOther = JSONObject()
                probeOther.put("profiles", newProfiles)
                for (spec in AiProfileStore.extractSpecs(probeOther)) {
                    if (AiProfileStore.isUsableProfile(spec)) {
                        hasOtherUsable = true
                        break
                    }
                }

                val port = localCfg?.optInt("port", LocalModelStore.DEFAULT_PORT) ?: LocalModelStore.DEFAULT_PORT
                val compactPrompt = localCfg == null || localCfg.optBoolean("compactLocalPrompt", true)
                var maxLocalTools = localCfg?.optInt("maxLocalTools", LocalModelStore.DEFAULT_MAX_LOCAL_TOOLS)
                    ?: LocalModelStore.DEFAULT_MAX_LOCAL_TOOLS
                if (maxLocalTools < AiProfileStore.MIN_LOCAL_TOOLS) {
                    maxLocalTools = AiProfileStore.MIN_LOCAL_TOOLS
                }
                if (maxLocalTools > AiProfileStore.MAX_LOCAL_TOOLS) {
                    maxLocalTools = AiProfileStore.MAX_LOCAL_TOOLS
                }

                val profile = JSONObject()
                profile.put("id", LOCAL_PROFILE_ID)
                profile.put("name", LOCAL_PROFILE_NAME)
                profile.put("providerId", "custom")
                profile.put("apiKey", "")
                profile.put("baseUrl", "http://127.0.0.1:$port/v1")
                profile.put("wireProtocol", "openai")
                profile.put("enabled", true)
                profile.put("managedLocalLlm", true)
                profile.put("compactLocalPrompt", compactPrompt)
                profile.put("maxLocalTools", maxLocalTools)
                profile.put("models", modelsArr)
                newProfiles.put(profile)

                // Ensure local models appear in the Model Picker even if cloud BYOK was never enabled.
                cfg.put("enabled", true)
                if (hasOtherUsable) {
                    cfg.put("multiProviderMode", true)
                } else {
                    cfg.put("activeProfileId", LOCAL_PROFILE_ID)
                }
            } else {
                if (LOCAL_PROFILE_ID == cfg.optString("activeProfileId", "")) {
                    cfg.put("activeProfileId", "")
                }
                if (hadLocalProfile && newProfiles.length() == 0) {
                    cfg.put("enabled", false)
                }
            }
            cfg.put("profiles", newProfiles)
            cfg
        } catch (_: Exception) {
            existingCfg ?: JSONObject()
        }
    }

    private fun emitEvent(emitter: EventEmitter?, type: String, message: String?) {
        if (emitter == null) {
            return
        }
        try {
            val ev = JSONObject()
            ev.put("type", type)
            ev.put("message", message ?: "")
            emitter.onEvent(ev)
        } catch (_: Exception) {
        }
    }
}

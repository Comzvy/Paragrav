package com.paragrav.ai.local

import android.annotation.TargetApi
import android.content.Context
import android.os.Build
import org.json.JSONArray
import org.json.JSONObject
import java.io.ByteArrayOutputStream
import java.io.File
import java.nio.charset.StandardCharsets
import java.util.Locale
import java.util.concurrent.TimeUnit

/**
 * Safe Android NPU hardware detection (Google Tensor TPU, Qualcomm Hexagon,
 * MediaTek APU, Samsung Exynos NPU, Kirin NPU, and Android NNAPI) plus
 * cached `llama-server --list-devices` backend enumeration.
 */
object LocalAcceleratorDetector {

    private const val DEVICE_PROBE_TIMEOUT_MS = 2_500L
    private const val CACHE_TTL_MS = 15_000L

    private val GOOGLE_TPU_PATHS = arrayOf(
        "/dev/edgetpu",
        "/dev/edgetpu-soc",
        "/dev/abrolhos",
        "/vendor/lib64/libedgetpu_client.google.so",
        "/vendor/lib64/libedgetpu_litert.so",
        "/vendor/lib64/libedgetpu_tachyon.google.so",
        "/vendor/lib64/libedgetpu_util.so",
        "/vendor/lib64/com.google.edgetpu_app_service-V10-ndk.so",
        "/vendor/lib64/com.google.edgetpu_vendor_service-V2-ndk.so",
        "/vendor/lib64/libdarwinn_hal.so"
    )

    private val QUALCOMM_NPU_PATHS = arrayOf(
        "/dev/adsprpc-smd",
        "/dev/fastrpc-cdsp",
        "/dev/fastrpc-cdsp-secure",
        "/vendor/lib64/libQnnHtp.so",
        "/vendor/lib64/libQnnSystem.so",
        "/vendor/lib64/libcdsprpc.so",
        "/vendor/lib64/libhexagon_nn_stub.so"
    )

    private val MEDIATEK_NPU_PATHS = arrayOf(
        "/dev/apusys",
        "/dev/mdla",
        "/vendor/lib64/libneuron_runtime.so",
        "/vendor/lib64/libneuronusdk_adapter.mtk.so",
        "/vendor/lib64/libapu_mdw.so"
    )

    private val SAMSUNG_NPU_PATHS = arrayOf(
        "/dev/npu",
        "/vendor/lib64/libeden_rt.so",
        "/vendor/lib64/libenn_user.so"
    )

    private val KIRIN_NPU_PATHS = arrayOf(
        "/vendor/lib64/libhiai.so",
        "/vendor/lib64/libhiai_hcl_model_runtime.so"
    )

    private val NNAPI_PATHS = arrayOf(
        "/system/lib64/libneuralnetworks.so",
        "/apex/com.android.neuralnetworks/lib64/libneuralnetworks.so",
        "/vendor/lib64/libnnapi.so"
    )

    internal val NPU_GGML_LIBS = arrayOf(
        "libggml-hexagon.so",
        "libggml-qnn.so",
        "libggml-nnapi.so",
        "libggml-npu.so",
        "libggml-tpu.so",
        "libggml-cann.so"
    )

    private val SAFE_DEVICE_ID_REGEX = Regex("^[A-Za-z0-9_.:-]+$")
    private val QUALCOMM_SOC_REGEX = Regex("(^|[^a-z0-9])(sm[0-9]{4}|sdm[0-9]{3,4}|sd[0-9]{3,4}|qcs[0-9]{4}|qcm[0-9]{4}|msm[0-9]{4})([^a-z0-9]|$)")
    private val MEDIATEK_SOC_REGEX = Regex("(^|[^a-z0-9])mt[0-9]{4}[a-z0-9]*([^a-z0-9]|$)")
    private val SAMSUNG_SOC_REGEX = Regex("(^|[^a-z0-9])(s5e[0-9]{4}|erd[0-9]{4}|universal[0-9]{4})([^a-z0-9]|$)")
    private val GOOGLE_TENSOR_PLATFORM_REGEX = Regex("(^|[^a-z0-9])(gs101|gs201|zuma|zumapro|laguna|whitechapel|cloudripper|abrolhos)([^a-z0-9]|$)")

    internal data class DeviceHardwareSignals(
        val socManufacturer: String = "",
        val socModel: String = "",
        val hardware: String = "",
        val board: String = "",
        val platform: String = "",
        val chipname: String = "",
        val deviceManufacturer: String = "",
        val deviceModel: String = "",
        val sdkInt: Int = 0,
        val presentFiles: Set<String> = emptySet()
    )

    data class NpuHardwareInfo(
        @JvmField val detected: Boolean,
        @JvmField val name: String,
        @JvmField val vendor: String,
        @JvmField val kind: String,
        @JvmField val socModel: String,
        @JvmField val nnapiAvailable: Boolean
    ) {
        fun toJson(): JSONObject {
            val obj = JSONObject()
            try {
                obj.put("detected", detected)
                obj.put("name", name)
                obj.put("vendor", vendor)
                obj.put("kind", kind)
                obj.put("socModel", socModel)
                obj.put("nnapiAvailable", nnapiAvailable)
            } catch (_: Exception) {
            }
            return obj
        }
    }

    data class RuntimeDevice(
        @JvmField val id: String,
        @JvmField val description: String,
        @JvmField val category: String // npu | vulkan | opencl | gpu | cpu | other
    ) {
        fun toJson(): JSONObject {
            val obj = JSONObject()
            try {
                obj.put("id", id)
                obj.put("description", description)
                obj.put("category", category)
            } catch (_: Exception) {
            }
            return obj
        }
    }

    data class CpuHardwareInfo(
        @JvmField val totalCores: Int,
        @JvmField val perfCores: Int,
        @JvmField val primeCores: Int,
        @JvmField val maxCpuFreqMhz: Int,
        @JvmField val features: List<String>,
        @JvmField val recommendedThreads: Int,
        @JvmField val topologyDetected: Boolean
    ) {
        fun toJson(): JSONObject {
            val obj = JSONObject()
            try {
                obj.put("totalCores", totalCores)
                obj.put("perfCores", perfCores)
                obj.put("primeCores", primeCores)
                obj.put("maxCpuFreqMhz", maxCpuFreqMhz)
                val arr = JSONArray()
                for (f in features) arr.put(f)
                obj.put("cpuFeatures", arr)
                obj.put("recommendedThreads", recommendedThreads)
                obj.put("topologyDetected", topologyDetected)
            } catch (_: Exception) {
            }
            return obj
        }
    }

    data class RuntimeDeviceProbeResult(
        @JvmField val probed: Boolean,
        @JvmField val devices: List<RuntimeDevice>,
        @JvmField val hasNpuBackendLib: Boolean,
        @JvmField val hasVulkanBackendLib: Boolean,
        @JvmField val hasOpenClBackendLib: Boolean,
        @JvmField val probeError: String = ""
    ) {
        val preferredNpuDevice: RuntimeDevice?
            get() = devices.firstOrNull { it.category == "npu" && isSafeDeviceId(it.id) }

        val preferredVulkanDevice: RuntimeDevice?
            get() = devices.firstOrNull { it.category == "vulkan" && isSafeDeviceId(it.id) }

        val preferredOpenClDevice: RuntimeDevice?
            get() = devices.firstOrNull { it.category == "opencl" && isSafeDeviceId(it.id) }

        val nativeNpuSupported: Boolean
            get() = if (probed) preferredNpuDevice != null else (preferredNpuDevice != null || hasNpuBackendLib)

        companion object {
            @JvmStatic
            fun empty(): RuntimeDeviceProbeResult = RuntimeDeviceProbeResult(
                probed = false,
                devices = emptyList(),
                hasNpuBackendLib = false,
                hasVulkanBackendLib = false,
                hasOpenClBackendLib = false
            )
        }
    }

    private val CACHE_LOCK = Any()
    @Volatile private var cachedHardware: NpuHardwareInfo? = null
    @Volatile private var cachedCpuHardware: CpuHardwareInfo? = null
    @Volatile private var cachedProbeFingerprint: String = ""
    @Volatile private var cachedProbeTimestampMs: Long = 0L
    @Volatile private var cachedProbeResult: RuntimeDeviceProbeResult? = null

    @JvmStatic
    fun invalidateCache() {
        synchronized(CACHE_LOCK) {
            cachedProbeFingerprint = ""
            cachedProbeTimestampMs = 0L
            cachedProbeResult = null
        }
    }

    @JvmStatic
    fun detectCpuHardware(): CpuHardwareInfo {
        cachedCpuHardware?.let { return it }
        val totalCores = maxOf(1, Runtime.getRuntime().availableProcessors())
        val maxFreqsKhz = ArrayList<Int>(totalCores)
        for (i in 0 until totalCores) {
            val f = readCpuMaxFreqKhz(File("/sys/devices/system/cpu/cpu$i/cpufreq/cpuinfo_max_freq"))
            if (f > 0) maxFreqsKhz.add(f)
        }
        val (perfCores, primeCores) = computePerfCoreCount(maxFreqsKhz)
        val maxMhz = if (maxFreqsKhz.isNotEmpty()) Math.round(maxFreqsKhz.max() / 1000.0).toInt() else 0
        val features = parseCpuFeatures(readProcCpuinfoText())
        val recThreads = computeRecommendedThreads(totalCores, perfCores)
        val topologyDetected = perfCores > 0 && maxFreqsKhz.size >= 2 &&
            maxFreqsKhz.any { it > 0 && it < maxFreqsKhz.max() * 0.72 }
        val info = CpuHardwareInfo(
            totalCores = totalCores,
            perfCores = perfCores,
            primeCores = primeCores,
            maxCpuFreqMhz = maxMhz,
            features = features,
            recommendedThreads = recThreads,
            topologyDetected = topologyDetected
        )
        cachedCpuHardware = info
        return info
    }

    internal fun computePerfCoreCount(maxFreqsKhz: List<Int>): Pair<Int, Int> {
        val positive = maxFreqsKhz.filter { it > 0 }
        if (positive.isEmpty()) return 0 to 0
        val maxFreq = positive.max()
        val minFreq = positive.min()
        if (maxFreq == minFreq) return 0 to 0
        val perfThreshold = maxFreq * 0.72
        val primeThreshold = maxFreq * 0.92
        val perf = positive.count { it >= perfThreshold }
        val prime = positive.count { it >= primeThreshold }
        return perf to prime
    }

    internal fun computeRecommendedThreads(totalCores: Int, perfCores: Int): Int {
        val safeTotal = maxOf(1, totalCores)
        if (perfCores > 0) {
            return perfCores.coerceIn(1, safeTotal)
        }
        return maxOf(2, minOf(6, safeTotal - 2)).coerceAtMost(safeTotal)
    }

    internal fun parseCpuFeatures(procCpuinfo: String?): List<String> {
        if (procCpuinfo.isNullOrBlank()) return emptyList()
        var featuresLine = ""
        for (raw in procCpuinfo.split('\n')) {
            val line = raw.trim()
            if (line.startsWith("Features", ignoreCase = true) && line.contains(':')) {
                featuresLine = line.substringAfter(':').lowercase(Locale.US)
                break
            }
        }
        if (featuresLine.isBlank()) return emptyList()
        val tokens = featuresLine.split(Regex("\\s+")).filter { it.isNotEmpty() }.toSet()
        val out = ArrayList<String>(6)
        if (tokens.contains("asimddp") || tokens.contains("dotprod")) out.add("dotprod")
        if (tokens.contains("i8mm")) out.add("i8mm")
        if (tokens.contains("asimdhp") || tokens.contains("fphp")) out.add("fp16")
        if (tokens.contains("bf16")) out.add("bf16")
        if (tokens.contains("sve2")) out.add("sve2")
        else if (tokens.contains("sve")) out.add("sve")
        return out
    }

    private fun readCpuMaxFreqKhz(file: File): Int {
        return try {
            if (!file.isFile) return 0
            val raw = file.readText(Charsets.UTF_8).trim()
            raw.toIntOrNull() ?: 0
        } catch (_: Throwable) {
            0
        }
    }

    private fun readProcCpuinfoText(): String {
        return try {
            val f = File("/proc/cpuinfo")
            if (!f.isFile) "" else f.readText(Charsets.UTF_8)
        } catch (_: Throwable) {
            ""
        }
    }

    @JvmStatic
    fun isSafeDeviceId(deviceId: String?): Boolean {
        if (deviceId.isNullOrBlank()) return false
        val trimmed = deviceId.trim()
        return trimmed.length <= 64 && SAFE_DEVICE_ID_REGEX.matches(trimmed)
    }

    @JvmStatic
    fun hasNativeNpuBackendLib(libDir: File?): Boolean {
        if (libDir == null || !libDir.isDirectory) return false
        return NPU_GGML_LIBS.any { lib ->
            try {
                File(libDir, lib).isFile
            } catch (_: Throwable) {
                false
            }
        }
    }

    @JvmStatic
    fun detectHardwareNpu(): NpuHardwareInfo {
        cachedHardware?.let { return it }
        val info = classifyHardwareNpu(collectDeviceSignals())
        cachedHardware = info
        return info
    }

    internal fun collectDeviceSignals(): DeviceHardwareSignals {
        val sdkInt = safeSdkInt()
        val socMfgBuild = if (sdkInt >= 31) Api31.socManufacturer() else ""
        val socModelBuild = if (sdkInt >= 31) Api31.socModel() else ""
        val socMfg = firstNonBlank(socMfgBuild, readSystemProperty("ro.soc.manufacturer"))
        val socModel = firstNonBlank(socModelBuild, readSystemProperty("ro.soc.model"))
        val hardware = firstNonBlank(safeBuildField { Build.HARDWARE }, readSystemProperty("ro.hardware"))
        val board = firstNonBlank(safeBuildField { Build.BOARD }, readSystemProperty("ro.product.board"))
        val platform = readSystemProperty("ro.board.platform")
        val chipname = firstNonBlank(
            readSystemProperty("ro.hardware.chipname"),
            readSystemProperty("ro.mediatek.platform")
        )
        val deviceMfg = safeBuildField { Build.MANUFACTURER }
        val deviceModel = safeBuildField { Build.MODEL }

        val present = LinkedHashSet<String>()
        val probePaths = sequenceOf(
            GOOGLE_TPU_PATHS,
            QUALCOMM_NPU_PATHS,
            MEDIATEK_NPU_PATHS,
            SAMSUNG_NPU_PATHS,
            KIRIN_NPU_PATHS,
            NNAPI_PATHS
        ).flatMap { it.asSequence() }
        for (path in probePaths) {
            if (safeFileExists(path)) {
                present.add(path)
            }
        }

        return DeviceHardwareSignals(
            socManufacturer = socMfg,
            socModel = socModel,
            hardware = hardware,
            board = board,
            platform = platform,
            chipname = chipname,
            deviceManufacturer = deviceMfg,
            deviceModel = deviceModel,
            sdkInt = sdkInt,
            presentFiles = present
        )
    }

    @JvmStatic
    internal fun classifyHardwareNpu(signals: DeviceHardwareSignals): NpuHardwareInfo {
        val socMfg = signals.socManufacturer.trim().lowercase(Locale.US)
        val socModelRaw = signals.socModel.trim()
        val socModel = socModelRaw.lowercase(Locale.US)
        val hardware = signals.hardware.trim().lowercase(Locale.US)
        val board = signals.board.trim().lowercase(Locale.US)
        val platform = signals.platform.trim().lowercase(Locale.US)
        val chipname = signals.chipname.trim().lowercase(Locale.US)
        val combined = "$socMfg $socModel $hardware $board $platform $chipname"
        val files = signals.presentFiles
        val nnapiAvailable = signals.sdkInt >= 27 || NNAPI_PATHS.any { files.contains(it) }
        val displaySoc = firstNonBlank(socModelRaw, signals.chipname.trim(), signals.platform.trim())

        // 1. Google Tensor / Google TPU
        val hasGoogleFile = GOOGLE_TPU_PATHS.any { files.contains(it) }
        val isGoogleTensor = hasGoogleFile ||
            socMfg.contains("google") ||
            socModel.contains("tensor") ||
            combined.contains("edgetpu") ||
            GOOGLE_TENSOR_PLATFORM_REGEX.containsMatchIn(combined)
        if (isGoogleTensor) {
            return NpuHardwareInfo(
                detected = true,
                name = "Google TPU",
                vendor = "google",
                kind = "tpu",
                socModel = displaySoc,
                nnapiAvailable = nnapiAvailable
            )
        }

        // 2. Qualcomm Hexagon NPU
        val hasQualcommFile = QUALCOMM_NPU_PATHS.any { files.contains(it) }
        val isQualcomm = hasQualcommFile ||
            socMfg.contains("qualcomm") ||
            socMfg == "qti" ||
            socMfg.contains("qti") ||
            combined.contains("snapdragon") ||
            combined.contains("oryon") ||
            combined.contains("qcom") ||
            combined.contains("kalama") ||
            combined.contains("pineapple") ||
            combined.contains("lahaina") ||
            combined.contains("waipio") ||
            QUALCOMM_SOC_REGEX.containsMatchIn(combined)
        if (isQualcomm) {
            return NpuHardwareInfo(
                detected = true,
                name = "Qualcomm Hexagon",
                vendor = "qualcomm",
                kind = "htp",
                socModel = displaySoc,
                nnapiAvailable = nnapiAvailable
            )
        }

        // 3. MediaTek APU
        val hasMediaTekFile = MEDIATEK_NPU_PATHS.any { files.contains(it) }
        val isMediaTek = hasMediaTekFile ||
            socMfg.contains("mediatek") ||
            socMfg == "mtk" ||
            combined.contains("dimensity") ||
            combined.contains("helio") ||
            MEDIATEK_SOC_REGEX.containsMatchIn(combined)
        if (isMediaTek) {
            return NpuHardwareInfo(
                detected = true,
                name = "MediaTek APU",
                vendor = "mediatek",
                kind = "apu",
                socModel = displaySoc,
                nnapiAvailable = nnapiAvailable
            )
        }

        // 4. Samsung Exynos NPU
        val hasSamsungFile = SAMSUNG_NPU_PATHS.any { files.contains(it) }
        val isSamsung = hasSamsungFile ||
            socMfg.contains("samsung") ||
            socMfg == "lsi" ||
            combined.contains("exynos") ||
            SAMSUNG_SOC_REGEX.containsMatchIn(combined)
        if (isSamsung) {
            return NpuHardwareInfo(
                detected = true,
                name = "Samsung NPU",
                vendor = "samsung",
                kind = "npu",
                socModel = displaySoc,
                nnapiAvailable = nnapiAvailable
            )
        }

        // 5. HiSilicon Kirin NPU
        val hasKirinFile = KIRIN_NPU_PATHS.any { files.contains(it) }
        val isKirin = hasKirinFile ||
            socMfg.contains("hisilicon") ||
            socMfg.contains("huawei") ||
            combined.contains("kirin")
        if (isKirin) {
            return NpuHardwareInfo(
                detected = true,
                name = "Kirin NPU",
                vendor = "hisilicon",
                kind = "npu",
                socModel = displaySoc,
                nnapiAvailable = nnapiAvailable
            )
        }

        // 6. Generic Android NNAPI
        if (nnapiAvailable) {
            return NpuHardwareInfo(
                detected = true,
                name = "Android NNAPI",
                vendor = "android",
                kind = "nnapi",
                socModel = displaySoc,
                nnapiAvailable = true
            )
        }

        return NpuHardwareInfo(
            detected = false,
            name = "NPU",
            vendor = "unknown",
            kind = "none",
            socModel = displaySoc,
            nnapiAvailable = false
        )
    }

    /**
     * Parses stdout/stderr from `llama-server --list-devices` into classified [RuntimeDevice] items.
     */
    @JvmStatic
    internal fun parseListDevicesOutput(output: String?): List<RuntimeDevice> {
        if (output.isNullOrBlank()) return emptyList()
        val lines = output.split('\n')
        var inDeviceList = false
        val found = ArrayList<RuntimeDevice>()
        val seenIds = HashSet<String>()

        for (rawLine in lines) {
            val line = rawLine.trim()
            if (line.isEmpty()) continue
            if (line.equals("Available devices:", ignoreCase = true) ||
                line.lowercase(Locale.US).startsWith("available devices:")
            ) {
                inDeviceList = true
                continue
            }
            if (!inDeviceList) continue
            if (line.equals("(none)", ignoreCase = true) || line.equals("none", ignoreCase = true)) {
                continue
            }
            val colon = line.indexOf(':')
            if (colon <= 0) continue
            val id = line.substring(0, colon).trim()
            val desc = line.substring(colon + 1).trim()
            if (!isSafeDeviceId(id)) continue
            val lowerId = id.lowercase(Locale.US)
            if (lowerId.startsWith("ggml_") || lowerId == "main" || lowerId == "load_backend") {
                continue
            }
            if (seenIds.add(id)) {
                found.add(RuntimeDevice(id = id, description = desc, category = classifyRuntimeDevice(id, desc)))
            }
        }
        return found
    }

    @JvmStatic
    internal fun classifyRuntimeDevice(deviceId: String, description: String): String {
        val id = deviceId.trim().lowercase(Locale.US)
        val desc = description.trim().lowercase(Locale.US)

        if (id.startsWith("htp") ||
            id.startsWith("hexagon") ||
            id.startsWith("qnn") ||
            id.startsWith("nnapi") ||
            id.startsWith("npu") ||
            id.startsWith("tpu") ||
            id.startsWith("edgetpu") ||
            id.startsWith("apu") ||
            id.startsWith("cdsp") ||
            id.startsWith("dsp") ||
            id.startsWith("cann") ||
            id.startsWith("rknn") ||
            id.startsWith("neuron") ||
            desc.contains("hexagon") ||
            desc.contains("qnn") ||
            desc.contains("nnapi") ||
            desc.contains("edgetpu") ||
            desc.contains("google tpu") ||
            desc.contains("tensor processing") ||
            desc.contains("mediatek apu") ||
            desc.contains("neural") ||
            desc.contains(" npu") ||
            desc.startsWith("npu")
        ) {
            return "npu"
        }
        if (id.startsWith("vulkan") || desc.contains("vulkan")) {
            return "vulkan"
        }
        if (id.startsWith("opencl") || id.startsWith("ocl") || desc.contains("opencl")) {
            return "opencl"
        }
        if (id.startsWith("cuda") || id.startsWith("rocm") || id.startsWith("hip") ||
            id.startsWith("metal") || id.startsWith("sycl") || id.startsWith("kompute") ||
            id.startsWith("gpu")
        ) {
            return "gpu"
        }
        if (id.startsWith("cpu")) {
            return "cpu"
        }
        return "other"
    }

    /**
     * Probes the installed `llama-server` binary (`--list-devices`) and `$PREFIX/lib/libggml-*.so`
     * with caching so UI polling stays fast and non-intrusive.
     */
    @JvmStatic
    fun probeRuntimeDevices(ctx: Context?, forceRefresh: Boolean = false): RuntimeDeviceProbeResult {
        if (ctx == null) return RuntimeDeviceProbeResult.empty()
        val prefixDir = LocalLlmManager.getPrefixDir(ctx)
        val bin = LocalLlmManager.getLlamaServerBinary(ctx)
        val libDir = File(prefixDir, "lib")
        val hasNpuLib = hasNativeNpuBackendLib(libDir)
        val hasVulkanLib = safeFileExists(File(libDir, "libggml-vulkan.so"))
        val hasOpenClLib = safeFileExists(File(libDir, "libggml-opencl.so"))

        if (!bin.isFile || !bin.canExecute()) {
            return RuntimeDeviceProbeResult(
                probed = false,
                devices = emptyList(),
                hasNpuBackendLib = hasNpuLib,
                hasVulkanBackendLib = hasVulkanLib,
                hasOpenClBackendLib = hasOpenClLib
            )
        }

        val fingerprint = buildProbeFingerprint(bin, libDir)
        val now = System.currentTimeMillis()
        if (!forceRefresh) {
            synchronized(CACHE_LOCK) {
                val cached = cachedProbeResult
                if (cached != null &&
                    cachedProbeFingerprint == fingerprint &&
                    (now - cachedProbeTimestampMs) < CACHE_TTL_MS
                ) {
                    return cached
                }
            }
        }

        val fresh = runListDevicesProbe(ctx, prefixDir, bin, hasNpuLib, hasVulkanLib, hasOpenClLib)
        synchronized(CACHE_LOCK) {
            cachedProbeFingerprint = fingerprint
            cachedProbeTimestampMs = System.currentTimeMillis()
            cachedProbeResult = fresh
        }
        return fresh
    }

    @JvmStatic
    @JvmOverloads
    fun buildRuntimeNpuJson(
        hw: NpuHardwareInfo,
        probe: RuntimeDeviceProbeResult,
        fallbackBackend: String,
        liteRtInstalled: Boolean = false,
        liteRtNpuReady: Boolean = false
    ): JSONObject {
        val obj = JSONObject()
        try {
            val npuDev = probe.preferredNpuDevice
            val llamaNativeSupported = probe.nativeNpuSupported
            val nativeSupported = llamaNativeSupported || liteRtNpuReady
            obj.put("hardwareDetected", hw.detected)
            obj.put("name", hw.name)
            obj.put("vendor", hw.vendor)
            obj.put("kind", hw.kind)
            obj.put("socModel", hw.socModel)
            obj.put("nnapiAvailable", hw.nnapiAvailable)
            obj.put("nativeSupported", nativeSupported)
            obj.put("llamaNativeSupported", llamaNativeSupported)
            obj.put("liteRtInstalled", liteRtInstalled)
            obj.put("liteRtNpuReady", liteRtNpuReady)
            obj.put("deviceId", npuDev?.id ?: "")
            obj.put("deviceDescription", npuDev?.description ?: "")
            obj.put("fallbackBackend", fallbackBackend)
            obj.put("statusMessage", buildNpuStatusMessage(hw, probe, fallbackBackend, liteRtInstalled, liteRtNpuReady))

            val devArr = JSONArray()
            for (d in probe.devices) {
                devArr.put(d.toJson())
            }
            obj.put("devices", devArr)
        } catch (_: Exception) {
        }
        return obj
    }

    @JvmStatic
    @JvmOverloads
    internal fun buildNpuStatusMessage(
        hw: NpuHardwareInfo,
        probe: RuntimeDeviceProbeResult,
        fallbackBackend: String,
        liteRtInstalled: Boolean = false,
        liteRtNpuReady: Boolean = false
    ): String {
        val npuDev = probe.preferredNpuDevice
        val fbLabel = fallbackBackend.uppercase(Locale.US)
        if (npuDev != null && liteRtNpuReady) {
            val label = if (hw.detected && hw.name.isNotBlank()) hw.name else npuDev.description.ifBlank { "NPU" }
            return "$label native NPU ready for LiteRT-LM (.litertlm/.litert) and llama.cpp (${npuDev.id})."
        }
        if (npuDev != null) {
            val label = if (hw.detected && hw.name.isNotBlank()) hw.name else npuDev.description.ifBlank { "NPU" }
            return "$label native NPU backend ready (${npuDev.id})."
        }
        if (liteRtNpuReady && hw.detected) {
            return "${hw.name} NPU ready for LiteRT-LM (.litertlm / .litert) models (GGUF models fall back to $fbLabel)."
        }
        if (hw.detected) {
            val suffix = if (hw.kind == "tpu" || hw.kind == "nnapi") "${hw.name}/NNAPI" else hw.name
            if (liteRtInstalled) {
                return "${hw.name} detected; LiteRT-LM will try NPU and fall back cleanly to GPU/$fbLabel if unsupported."
            }
            return "${hw.name} detected; install LiteRT-LM for NPU (.litertlm/.litert) models — current llama.cpp runtime has no native $suffix backend and falls back to $fbLabel."
        }
        return "No dedicated NPU detected; selecting NPU will fall back cleanly to $fbLabel."
    }

    private fun runListDevicesProbe(
        ctx: Context,
        prefixDir: File,
        bin: File,
        hasNpuLib: Boolean,
        hasVulkanLib: Boolean,
        hasOpenClLib: Boolean
    ): RuntimeDeviceProbeResult {
        var proc: Process? = null
        return try {
            val pb = ProcessBuilder(bin.absolutePath, "--list-devices")
            val env = pb.environment()
            env["HOME"] = ctx.filesDir.absolutePath
            env["PREFIX"] = prefixDir.absolutePath
            env["LD_LIBRARY_PATH"] = File(prefixDir, "lib").absolutePath
            pb.directory(ctx.filesDir)
            pb.redirectErrorStream(true)
            proc = pb.start()

            val cap = ByteArrayOutputStream()
            val pRef = proc
            val reader = Thread({
                try {
                    pRef.inputStream.use { input ->
                        val buf = ByteArray(1024)
                        var total = 0
                        while (true) {
                            val n = input.read(buf)
                            if (n == -1) break
                            val keep = minOf(n, 16_384 - total)
                            if (keep > 0) {
                                cap.write(buf, 0, keep)
                                total += keep
                            }
                        }
                    }
                } catch (_: Throwable) {
                }
            }, "AgyLlamaDevProbe")
            reader.isDaemon = true
            reader.start()

            val finished = try {
                com.paragrav.util.ProcessUtils.waitFor(proc, DEVICE_PROBE_TIMEOUT_MS, TimeUnit.MILLISECONDS)
            } catch (_: Throwable) {
                false
            }
            if (!finished) {
                com.paragrav.util.ProcessUtils.destroyForciblyCompat(proc)
                return RuntimeDeviceProbeResult(
                    probed = false,
                    devices = emptyList(),
                    hasNpuBackendLib = hasNpuLib,
                    hasVulkanBackendLib = hasVulkanLib,
                    hasOpenClBackendLib = hasOpenClLib,
                    probeError = "Timed out probing llama-server --list-devices"
                )
            }
            try {
                reader.join(500L)
            } catch (_: InterruptedException) {
                Thread.currentThread().interrupt()
            }
            val out = String(cap.toByteArray(), StandardCharsets.UTF_8)
            val devices = parseListDevicesOutput(out)
            RuntimeDeviceProbeResult(
                probed = true,
                devices = devices,
                hasNpuBackendLib = hasNpuLib,
                hasVulkanBackendLib = hasVulkanLib,
                hasOpenClBackendLib = hasOpenClLib
            )
        } catch (e: Throwable) {
            RuntimeDeviceProbeResult(
                probed = false,
                devices = emptyList(),
                hasNpuBackendLib = hasNpuLib,
                hasVulkanBackendLib = hasVulkanLib,
                hasOpenClBackendLib = hasOpenClLib,
                probeError = e.message ?: "Device probe failed"
            )
        } finally {
            if (proc != null) {
                try {
                    proc.outputStream.close()
                } catch (_: Throwable) {
                }
                val stillAlive = try {
                    proc.exitValue()
                    false
                } catch (_: IllegalThreadStateException) {
                    true
                } catch (_: Throwable) {
                    false
                }
                if (stillAlive) {
                    com.paragrav.util.ProcessUtils.destroyForciblyCompat(proc)
                }
            }
        }
    }

    private fun buildProbeFingerprint(bin: File, libDir: File): String {
        val sb = StringBuilder()
        sb.append(bin.absolutePath).append(':').append(bin.length()).append(':').append(bin.lastModified())
        val libs = try {
            libDir.listFiles { _, name -> name.startsWith("libggml-") && name.endsWith(".so") }
        } catch (_: Throwable) {
            null
        }
        if (libs != null) {
            libs.sortBy { it.name }
            for (f in libs) {
                sb.append('|').append(f.name).append(':').append(f.length()).append(':').append(f.lastModified())
            }
        }
        return sb.toString()
    }

    private fun safeSdkInt(): Int {
        return try {
            Build.VERSION.SDK_INT
        } catch (_: Throwable) {
            0
        }
    }

    private inline fun safeBuildField(getter: () -> String?): String {
        return try {
            val v = getter()?.trim().orEmpty()
            if (v.equals("unknown", ignoreCase = true)) "" else v
        } catch (_: Throwable) {
            ""
        }
    }

    private fun readSystemProperty(key: String): String {
        return try {
            val clazz = Class.forName("android.os.SystemProperties")
            val getMethod = clazz.getMethod("get", String::class.java, String::class.java)
            val raw = getMethod.invoke(null, key, "") as? String ?: ""
            val trimmed = raw.trim()
            if (trimmed.equals("unknown", ignoreCase = true)) "" else trimmed
        } catch (_: Throwable) {
            ""
        }
    }

    private fun safeFileExists(path: String): Boolean = safeFileExists(File(path))

    private fun safeFileExists(file: File): Boolean {
        return try {
            file.exists()
        } catch (_: Throwable) {
            false
        }
    }

    private fun firstNonBlank(vararg values: String?): String {
        for (v in values) {
            val trimmed = v?.trim().orEmpty()
            if (trimmed.isNotEmpty() && !trimmed.equals("unknown", ignoreCase = true)) {
                return trimmed
            }
        }
        return ""
    }

    @TargetApi(Build.VERSION_CODES.S)
    private object Api31 {
        fun socManufacturer(): String = safeBuildField { Build.SOC_MANUFACTURER }
        fun socModel(): String = safeBuildField { Build.SOC_MODEL }
    }
}

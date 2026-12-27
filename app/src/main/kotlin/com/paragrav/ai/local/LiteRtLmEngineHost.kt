package com.paragrav.ai.local

import android.annotation.TargetApi
import android.content.Context
import android.os.Build
import android.system.Os
import android.util.Log
import com.google.ai.edge.litertlm.LiteRtLmJni
import com.google.ai.edge.litertlm.NativeLibraryLoader
import com.google.ai.edge.litertlm.SamplerConfig
import com.google.ai.edge.litertlm.ThinkingConfig
import java.io.File
import java.io.IOException
import java.util.Locale
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicLong
import java.util.concurrent.atomic.AtomicReference

/**
 * Native lifecycle & inference host for Google AI Edge LiteRT-LM (`.litertlm` / `.litert`)
 * models with NPU (Google Tensor / Qualcomm Hexagon / MediaTek APU) -> GPU -> CPU
 * automatic fallback and zero-copy `.litert` container symlink bridging.
 */
object LiteRtLmEngineHost {

    private const val TAG = "LiteRtLmEngineHost"
    private const val STREAM_TIMEOUT_MIN = 10L

    private val NATIVE_LOAD_LOCK = Any()
    private val ENGINE_LOCK = Any()
    private val INFERENCE_LOCK = Any()
    private val CONVERSATION_LOCK = Any()

    @Volatile private var nativeLoaded = false
    @Volatile private var loadedLibDirPath = ""
    @Volatile private var engineHandle: Long = 0L
    @Volatile private var engineUnloading: Boolean = false
    @Volatile private var activeModelId: String = ""
    @Volatile private var activeModelPath: String = ""
    @Volatile private var activeFormat: LocalModelFormat = LocalModelFormat.LITERTLM
    @Volatile private var activeEffectiveBackend: String = "" // npu | gpu | cpu
    @Volatile private var activeRequestedBackend: String = ""
    @Volatile private var activeDeviceLabel: String = ""
    @Volatile private var activeNpuActive: Boolean = false
    @Volatile private var activeNpuName: String = ""
    @Volatile private var activeFallbackReason: String = ""
    @Volatile private var activeContextSize: Int = 0
    @Volatile private var activeSupportsThinking: Boolean = false
    @Volatile private var activeSupportsTools: Boolean = false
    @Volatile private var activeThreads: Int = 0
    @Volatile private var activeReasoningBudget: Int = 0

    private val ACTIVE_CONVERSATION_HANDLE = AtomicLong(0L)

    /** Internal native JNI indirection allowing pure-JVM concurrent lifecycle/UAF unit tests. */
    internal interface NativeOps {
        fun deleteEngine(enginePointer: Long)
        fun createConversation(
            enginePointer: Long,
            samplerConfig: SamplerConfig,
            prefaceMessagesJson: String,
            toolsJson: String,
            maxOutputTokens: Int,
            thinkingConfig: ThinkingConfig?
        ): Long
        fun sendMessageAsync(
            conversationPointer: Long,
            finalMessageJson: String,
            callback: LiteRtLmJni.JniMessageCallback,
            maxOutputTokens: Int,
            thinkingConfig: ThinkingConfig?
        )
        fun cancelConversation(conversationPointer: Long)
        fun deleteConversation(conversationPointer: Long)
    }

    internal object JniNativeOps : NativeOps {
        override fun deleteEngine(enginePointer: Long) {
            LiteRtLmJni.nativeDeleteEngine(enginePointer)
        }

        override fun createConversation(
            enginePointer: Long,
            samplerConfig: SamplerConfig,
            prefaceMessagesJson: String,
            toolsJson: String,
            maxOutputTokens: Int,
            thinkingConfig: ThinkingConfig?
        ): Long = LiteRtLmJni.nativeCreateConversation(
            enginePointer = enginePointer,
            samplerConfig = samplerConfig,
            messagesJsonString = prefaceMessagesJson,
            toolsDescriptionJsonString = toolsJson,
            channelsJsonString = null,
            extraContextJsonString = "{}",
            enableConversationConstrainedDecoding = false,
            filterChannelContentFromKvCache = null,
            chatTemplate = null,
            loraPath = null,
            audioLoraPath = null,
            prefillPrefaceOnInit = false,
            maxOutputToken = if (maxOutputTokens > 0) maxOutputTokens else -1,
            thinkingConfig = thinkingConfig,
            enableResponseFormat = false,
            enableSpeculativeDecoding = null,
            speculativeDecodingMode = null,
            speculativeDecodingLenience = null
        )

        override fun sendMessageAsync(
            conversationPointer: Long,
            finalMessageJson: String,
            callback: LiteRtLmJni.JniMessageCallback,
            maxOutputTokens: Int,
            thinkingConfig: ThinkingConfig?
        ) {
            LiteRtLmJni.nativeSendMessageAsync(
                conversationPointer = conversationPointer,
                messageJsonString = finalMessageJson,
                extraContextJsonString = "{}",
                callback = callback,
                visualTokenBudget = null,
                repetitionPenaltyConfig = null,
                noRepeatNgramConfig = null,
                suppressTokens = null,
                maxOutputToken = if (maxOutputTokens > 0) maxOutputTokens else -1,
                thinkingConfig = thinkingConfig,
                responseFormatType = 0,
                responseFormatSchemaOrPattern = null,
                toolChoiceType = 0,
                toolChoiceNames = null
            )
        }

        override fun cancelConversation(conversationPointer: Long) {
            LiteRtLmJni.nativeConversationCancelProcess(conversationPointer)
        }

        override fun deleteConversation(conversationPointer: Long) {
            LiteRtLmJni.nativeDeleteConversation(conversationPointer)
        }
    }

    @Volatile
    internal var nativeOps: NativeOps = JniNativeOps

    internal fun installEngineHandleForTest(handle: Long, ops: NativeOps) {
        synchronized(ENGINE_LOCK) {
            synchronized(INFERENCE_LOCK) {
                nativeOps = ops
                engineHandle = handle
                engineUnloading = false
            }
        }
    }

    internal fun resetForTest() {
        unloadModel()
        synchronized(ENGINE_LOCK) {
            synchronized(INFERENCE_LOCK) {
                nativeOps = JniNativeOps
                engineHandle = 0L
                engineUnloading = false
            }
        }
    }

    data class BackendAttempt(
        val logicalBackend: String,  // npu | gpu | cpu
        val jniBackendName: String,  // NPU | GOOGLE_TENSOR_ARTISAN | GPU | CPU
        val deviceLabel: String,
        val isNpu: Boolean
    )

    data class LoadResult(
        val ok: Boolean,
        val effectiveBackend: String = "",
        val requestedBackend: String = "",
        val deviceLabel: String = "",
        val npuActive: Boolean = false,
        val npuName: String = "",
        val fallbackReason: String = "",
        val effectiveContextSize: Int = 0,
        val supportsThinking: Boolean = false,
        val supportsTools: Boolean = false,
        val error: String = ""
    )

    interface StreamListener {
        fun onMessageJson(messageJson: String)
        fun onDone()
        fun onError(message: String)
    }

    private fun safeLogI(msg: String) {
        try {
            Log.i(TAG, msg)
        } catch (_: Throwable) {
        }
    }

    private fun safeLogW(msg: String) {
        try {
            Log.w(TAG, msg)
        } catch (_: Throwable) {
        }
    }

    @JvmStatic
    fun isEngineLoaded(): Boolean = engineHandle != 0L && !engineUnloading

    @JvmStatic
    fun getActiveModelId(): String = if (isEngineLoaded()) activeModelId else ""

    @JvmStatic
    fun getActiveEffectiveBackend(): String = if (isEngineLoaded()) activeEffectiveBackend else ""

    @JvmStatic
    fun getActiveRequestedBackend(): String = if (isEngineLoaded()) activeRequestedBackend else ""

    @JvmStatic
    fun getActiveDeviceLabel(): String = if (isEngineLoaded()) activeDeviceLabel else ""

    @JvmStatic
    fun isNpuActive(): Boolean = isEngineLoaded() && activeNpuActive

    @JvmStatic
    fun getActiveNpuName(): String = activeNpuName

    @JvmStatic
    fun getLastFallbackReason(): String = activeFallbackReason

    @JvmStatic
    fun getEffectiveContextSize(): Int = if (isEngineLoaded()) activeContextSize else 0

    @JvmStatic
    fun getActiveFormat(): LocalModelFormat = activeFormat

    @JvmStatic
    fun getActiveThreads(): Int = activeThreads

    @JvmStatic
    fun getActiveReasoningBudget(): Int = activeReasoningBudget

    /**
     * Pure planner deciding the ordered LiteRT-LM accelerator attempts (e.g. NPU -> GPU -> CPU)
     * given user preference, detected hardware, installed native libraries, and filename hints.
     */
    @JvmStatic
    internal fun resolveBackendAttempts(
        requestedBackend: String?,
        hw: LocalAcceleratorDetector.NpuHardwareInfo,
        hasGpuLib: Boolean,
        hasVendorNpuLib: Boolean,
        targetHint: LocalModelFormat.ArtifactTargetHint? = null
    ): List<BackendAttempt> {
        val req = requestedBackend?.trim()?.lowercase(Locale.US)?.ifEmpty { "npu" } ?: "npu"
        val attempts = ArrayList<BackendAttempt>(4)
        val hwName = if (hw.detected && hw.name.isNotBlank()) hw.name else "NPU"

        val preferGpuOnlyFromFile = targetHint != null && targetHint.acceleratorHint == "gpu"

        when (req) {
            "npu" -> {
                if (!preferGpuOnlyFromFile && hasVendorNpuLib && hw.detected) {
                    attempts.add(
                        BackendAttempt(
                            logicalBackend = "npu",
                            jniBackendName = "NPU",
                            deviceLabel = hwName,
                            isNpu = true
                        )
                    )
                    if (hw.vendor == "google") {
                        attempts.add(
                            BackendAttempt(
                                logicalBackend = "npu",
                                jniBackendName = "GOOGLE_TENSOR_ARTISAN",
                                deviceLabel = hwName,
                                isNpu = true
                            )
                        )
                    }
                } else if (!preferGpuOnlyFromFile && hw.detected && hw.vendor == "google") {
                    // Try Google Tensor built-in artisan backend even if external dispatch not present
                    attempts.add(
                        BackendAttempt(
                            logicalBackend = "npu",
                            jniBackendName = "GOOGLE_TENSOR_ARTISAN",
                            deviceLabel = hwName,
                            isNpu = true
                        )
                    )
                }
                if (hasGpuLib) {
                    attempts.add(
                        BackendAttempt(
                            logicalBackend = "gpu",
                            jniBackendName = "GPU",
                            deviceLabel = "LiteRT GPU",
                            isNpu = false
                        )
                    )
                }
                attempts.add(
                    BackendAttempt(
                        logicalBackend = "cpu",
                        jniBackendName = "CPU",
                        deviceLabel = "LiteRT CPU",
                        isNpu = false
                    )
                )
            }
            "vulkan", "opencl", "gpu" -> {
                if (hasGpuLib) {
                    attempts.add(
                        BackendAttempt(
                            logicalBackend = "gpu",
                            jniBackendName = "GPU",
                            deviceLabel = "LiteRT GPU",
                            isNpu = false
                        )
                    )
                }
                attempts.add(
                    BackendAttempt(
                        logicalBackend = "cpu",
                        jniBackendName = "CPU",
                        deviceLabel = "LiteRT CPU",
                        isNpu = false
                    )
                )
            }
            else -> {
                attempts.add(
                    BackendAttempt(
                        logicalBackend = "cpu",
                        jniBackendName = "CPU",
                        deviceLabel = "LiteRT CPU",
                        isNpu = false
                    )
                )
            }
        }
        return attempts
    }

    /**
     * Loads `libLiteRt.so`, optional `libLiteRtClGlAccelerator.so`, and `liblitertlm_jni.so`
     * in strict dependency order from the installed LiteRT-LM runtime directory.
     */
    @JvmStatic
    @Throws(IOException::class)
    fun ensureNativeLoaded(ctx: Context): File {
        synchronized(NATIVE_LOAD_LOCK) {
            val libDir = LiteRtLmRuntimeStore.resolveInstalledLibDir(ctx)
                ?: throw IOException(
                    "LiteRT-LM runtime is not installed. Tap 'Install LiteRT-LM' in Local Models settings."
                )

            if (nativeLoaded && loadedLibDirPath == libDir.absolutePath) {
                return libDir
            }

            // Already loaded in process?
            try {
                NativeLibraryLoader.nativeCheckLoaded()
                nativeLoaded = true
                loadedLibDirPath = libDir.absolutePath
                return libDir
            } catch (_: UnsatisfiedLinkError) {
            }

            configureVendorNpuEnv(libDir)

            val libLiteRt = File(libDir, LiteRtLmRuntimeStore.LIB_LITERT)
            val libGpu = File(libDir, LiteRtLmRuntimeStore.LIB_GPU_ACCEL)
            val libJni = File(libDir, LiteRtLmRuntimeStore.LIB_LITERTLM_JNI)

            try {
                if (libLiteRt.isFile) {
                    System.load(libLiteRt.absolutePath)
                }
                if (libGpu.isFile) {
                    try {
                        System.load(libGpu.absolutePath)
                    } catch (gpuErr: Throwable) {
                        safeLogW("Optional LiteRT GPU library load skipped: ${gpuErr.message}")
                    }
                }
                if (libJni.isFile) {
                    System.load(libJni.absolutePath)
                } else {
                    System.loadLibrary("litertlm_jni")
                }
                NativeLibraryLoader.nativeCheckLoaded()
                try {
                    // WARNING = 2 so native C++ doesn't flood logcat on mobile
                    LiteRtLmJni.nativeSetMinLogSeverity(2)
                } catch (_: Throwable) {
                }
                nativeLoaded = true
                loadedLibDirPath = libDir.absolutePath
                safeLogI("Loaded LiteRT-LM native runtime from ${libDir.absolutePath}")
                return libDir
            } catch (t: Throwable) {
                throw IOException("Failed to load LiteRT-LM native runtime: ${t.message}", t)
            }
        }
    }

    private fun configureVendorNpuEnv(libDir: File) {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.LOLLIPOP) return
        try {
            val dspDirs = ArrayList<String>()
            dspDirs.add(libDir.absolutePath)
            for (d in arrayOf("/vendor/lib/rfsa/adsp", "/vendor/dsp/cdsp", "/system/lib/rfsa/adsp")) {
                try {
                    if (File(d).isDirectory) dspDirs.add(d)
                } catch (_: Throwable) {
                }
            }
            if (dspDirs.size > 1) {
                Os.setenv("ADSP_LIBRARY_PATH", dspDirs.joinToString(";"), false)
            }
        } catch (_: Throwable) {
        }
    }

    /**
     * Zero-copy extension bridge for `.litert` files: when a `.litert` file starts with
     * `LITERTLM` or ZIP `PK` magic, creates a lightweight symlink ending in `.litertlm`
     * or `.task` under app cache so LiteRT-LM's C++ container loader opens the original
     * file directly without copying multi-GB weights.
     */
    @JvmStatic
    internal fun prepareModelPathForLiteRt(
        linkDir: File,
        modelFile: File,
        modelId: String,
        format: LocalModelFormat
    ): File {
        if (format != LocalModelFormat.LITERT) {
            return modelFile
        }
        val magic = LocalModelFormat.detectContainerMagic(modelFile)
        val targetExt = when (magic) {
            LocalModelFormat.CONTAINER_LITERTLM -> ".litertlm"
            LocalModelFormat.CONTAINER_ZIP_TASK -> ".task"
            else -> return modelFile
        }
        if (!linkDir.exists()) {
            linkDir.mkdirs()
        }
        val safeId = modelId.replace(Regex("[^A-Za-z0-9._-]"), "_").ifEmpty { "model" }
        val linkFile = File(linkDir, "$safeId$targetExt")
        try {
            if (linkFile.exists() || isSymlinkSafe(linkFile)) {
                linkFile.delete()
            }
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.LOLLIPOP) {
                try {
                    Os.symlink(modelFile.absolutePath, linkFile.absolutePath)
                    if (linkFile.exists()) {
                        return linkFile
                    }
                } catch (_: Throwable) {
                }
            }
            // Fallback for API 26+ NIO symlink, plus pure JVM tests (SDK_INT == 0).
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
                if (NioApi26.createSymbolicLink(linkFile, modelFile)) {
                    return linkFile
                }
            } else if (Build.VERSION.SDK_INT == 0) {
                if (JvmNio.createSymbolicLink(linkFile, modelFile)) {
                    return linkFile
                }
            }
        } catch (_: Throwable) {
        }
        return modelFile
    }

    private fun isSymlinkSafe(file: File): Boolean {
        return try {
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.LOLLIPOP) {
                val st = Os.lstat(file.path)
                st != null && android.system.OsConstants.S_ISLNK(st.st_mode)
            } else if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
                NioApi26.isSymbolicLink(file)
            } else if (Build.VERSION.SDK_INT == 0) {
                JvmNio.isSymbolicLink(file)
            } else {
                false
            }
        } catch (_: Throwable) {
            false
        }
    }

    /**
     * Loads a `.litertlm` or `.litert` model into LiteRT-LM with automatic NPU -> GPU -> CPU
     * fallback and reports effective backend, context window, and fallback diagnostics.
     */
    @JvmStatic
    fun loadModel(
        ctx: Context,
        modelId: String,
        modelFile: File,
        format: LocalModelFormat,
        requestedBackend: String,
        contextSize: Int,
        threads: Int,
        reasoningBudget: Int
    ): LoadResult {
        engineUnloading = true
        cancelActiveInference()
        synchronized(ENGINE_LOCK) {
            engineUnloading = true
            cancelActiveInference()
            synchronized(INFERENCE_LOCK) {
                unloadModelLocked()
            }

            val libDir = try {
                ensureNativeLoaded(ctx)
            } catch (e: Exception) {
                return LoadResult(ok = false, error = e.message ?: "LiteRT-LM native runtime unavailable")
            }

            val hw = LocalAcceleratorDetector.detectHardwareNpu()
            val hasGpuLib = File(libDir, LiteRtLmRuntimeStore.LIB_GPU_ACCEL).isFile
            val hasVendorNpuLib = LiteRtLmRuntimeStore.hasNpuDispatchForVendor(libDir, hw.vendor)
            val targetHint = LocalModelFormat.parseArtifactTargetHint(modelFile.name, format)
            val normReq = normalizeLiteRtRequestedBackend(requestedBackend)

            val launchFile = prepareModelPathForLiteRt(
                LiteRtLmRuntimeStore.getSymlinkDir(ctx),
                modelFile,
                modelId,
                format
            )

            // Inspect native ModelInfo if available (non-fatal if unsupported for a container)
            var probedMaxCtx = 0
            var probedThinking = false
            var probedTools = false
            var modelInfoHandle = 0L
            try {
                modelInfoHandle = LiteRtLmJni.nativeCreateModelInfo(launchFile.absolutePath)
                if (modelInfoHandle != 0L) {
                    probedMaxCtx = LiteRtLmJni.nativeMaxContextTokens(modelInfoHandle)
                    probedThinking = LiteRtLmJni.nativeSupportsThinking(modelInfoHandle)
                    probedTools = LiteRtLmJni.nativeSupportsFunctionCalling(modelInfoHandle)
                }
            } catch (t: Throwable) {
                safeLogW("ModelInfo probe note for ${modelFile.name}: ${t.message}")
            } finally {
                if (modelInfoHandle != 0L) {
                    try {
                        LiteRtLmJni.nativeDeleteModelInfo(modelInfoHandle)
                    } catch (_: Throwable) {
                    }
                }
            }

            val effectiveMaxTokens = if (probedMaxCtx > 0) {
                minOf(maxOf(1024, contextSize), probedMaxCtx)
            } else {
                maxOf(1024, contextSize)
            }

            val cacheDir = LiteRtLmRuntimeStore.getCacheDir(ctx).absolutePath
            val attempts = resolveBackendAttempts(normReq, hw, hasGpuLib, hasVendorNpuLib, targetHint)
            val failureReasons = ArrayList<String>()

            for (attempt in attempts) {
                val npuDirArg = if (attempt.jniBackendName == "NPU") libDir.absolutePath else ""
                val threadArg = if (attempt.jniBackendName == "CPU") maxOf(1, threads) else -1
                safeLogI(
                    "Initializing LiteRT-LM model=$modelId backend=${attempt.jniBackendName} " +
                        "maxTokens=$effectiveMaxTokens npuDir=$npuDirArg"
                )
                var createdHandle = 0L
                try {
                    val handle = LiteRtLmJni.nativeCreateEngine(
                        modelPath = launchFile.absolutePath,
                        backend = attempt.jniBackendName,
                        visionBackend = "",
                        audioBackend = "",
                        maxNumTokens = effectiveMaxTokens,
                        maxNumImages = -1,
                        cacheDir = cacheDir,
                        enableBenchmark = false,
                        enableSpeculativeDecoding = null,
                        npuLibraryDir = npuDirArg,
                        visionNpuLibraryDir = "",
                        audioNpuLibraryDir = "",
                        numOfThreads = threadArg,
                        audioNumOfThreads = -1,
                        visualTokenBudget = -1,
                        activationDataType = -1,
                        enableYnnpack = null,
                        speculativeDecodingMode = null,
                        speculativeDecodingLenience = null,
                        gpuUseIrModel = null,
                        enableNeonForNpuGreedySampling = null,
                        useHwMaskingForNpu = null,
                        useHwCacheUpdateForNpu = null,
                        useHwPleForNpu = null
                    )
                    if (handle == 0L) {
                        failureReasons.add("${attempt.deviceLabel}: returned null handle")
                        continue
                    }
                    createdHandle = handle

                    val fallbackReason = if (failureReasons.isNotEmpty()) {
                        "${normReq.uppercase(Locale.US)} unavailable (${failureReasons.first()}) -> running on ${attempt.deviceLabel}"
                    } else if (normReq == "npu" && !attempt.isNpu) {
                        if (!hasVendorNpuLib && hw.detected) {
                            "NPU (${hw.name}) dispatch library missing -> running on ${attempt.deviceLabel}"
                        } else if (targetHint.acceleratorHint == "gpu") {
                            "GPU-targeted LiteRT model -> running on ${attempt.deviceLabel}"
                        } else {
                            "NPU unavailable on this device -> running on ${attempt.deviceLabel}"
                        }
                    } else {
                        ""
                    }

                    val resolvedNpuName = if (hw.detected) hw.name else attempt.deviceLabel
                    synchronized(INFERENCE_LOCK) {
                        activeModelId = modelId
                        activeModelPath = launchFile.absolutePath
                        activeFormat = format
                        activeEffectiveBackend = attempt.logicalBackend
                        activeRequestedBackend = normReq
                        activeDeviceLabel = attempt.deviceLabel
                        activeNpuActive = attempt.isNpu
                        activeNpuName = resolvedNpuName
                        activeFallbackReason = fallbackReason
                        activeContextSize = effectiveMaxTokens
                        activeSupportsThinking = probedThinking
                        activeSupportsTools = probedTools
                        activeThreads = threads
                        activeReasoningBudget = reasoningBudget
                        engineUnloading = false
                        engineHandle = handle
                        createdHandle = 0L
                    }

                    return LoadResult(
                        ok = true,
                        effectiveBackend = attempt.logicalBackend,
                        requestedBackend = normReq,
                        deviceLabel = attempt.deviceLabel,
                        npuActive = attempt.isNpu,
                        npuName = resolvedNpuName,
                        fallbackReason = fallbackReason,
                        effectiveContextSize = effectiveMaxTokens,
                        supportsThinking = probedThinking,
                        supportsTools = probedTools
                    )
                } catch (t: Throwable) {
                    if (createdHandle != 0L) {
                        try {
                            nativeOps.deleteEngine(createdHandle)
                        } catch (_: Throwable) {
                        }
                        createdHandle = 0L
                    }
                    val msg = t.message?.trim()?.take(180) ?: t.javaClass.simpleName
                    safeLogW("LiteRT-LM ${attempt.jniBackendName} init failed for $modelId: $msg")
                    failureReasons.add("${attempt.deviceLabel}: $msg")
                }
            }

            val magic = LocalModelFormat.detectContainerMagic(modelFile)
            val errDetail = if (format == LocalModelFormat.LITERT && magic == LocalModelFormat.CONTAINER_FLATBUFFER) {
                "File '${modelFile.name}' appears to be a raw LiteRT FlatBuffer (.tflite) graph without an LLM tokenizer/bundle. " +
                    "Use a LiteRT-LM bundle (.litertlm or LiteRT-LM .litert) for chat inference. (${failureReasons.joinToString("; ")})"
            } else {
                "Failed to load LiteRT-LM model '${modelFile.name}': ${failureReasons.joinToString("; ")}"
            }
            return LoadResult(ok = false, error = errDetail)
        }
    }

    @JvmStatic
    fun unloadModel() {
        // Strict lock order: ENGINE_LOCK -> INFERENCE_LOCK -> CONVERSATION_LOCK.
        // Signal unloading & cancel active conversation first so any in-flight turn unblocks,
        // then acquire INFERENCE_LOCK under ENGINE_LOCK so nativeDeleteEngine never frees
        // the native C++ Engine while runConversationTurn holds a live conversation pointer.
        engineUnloading = true
        cancelActiveInference()
        synchronized(ENGINE_LOCK) {
            engineUnloading = true
            cancelActiveInference()
            synchronized(INFERENCE_LOCK) {
                unloadModelLocked()
            }
        }
    }

    private fun unloadModelLocked() {
        val h = engineHandle
        engineHandle = 0L
        activeModelId = ""
        activeModelPath = ""
        activeEffectiveBackend = ""
        activeRequestedBackend = ""
        activeDeviceLabel = ""
        activeNpuActive = false
        activeFallbackReason = ""
        activeContextSize = 0
        activeSupportsThinking = false
        activeSupportsTools = false
        if (h != 0L) {
            val pendingForEngine = synchronized(DEFERRED_CLEANUP_LOCK) {
                val cnt = DEFERRED_CONVS_BY_ENGINE[h] ?: 0
                if (cnt > 0) {
                    DEFERRED_ENGINE_DELETES.add(h)
                    true
                } else {
                    false
                }
            }
            if (!pendingForEngine) {
                try {
                    nativeOps.deleteEngine(h)
                } catch (_: Throwable) {
                }
            } else {
                safeLogW("Deferring native engine delete until stuck LiteRT-LM conversation finishes")
            }
        }
    }

    @JvmStatic
    fun cancelActiveInference() {
        synchronized(CONVERSATION_LOCK) {
            val conv = ACTIVE_CONVERSATION_HANDLE.get()
            if (conv != 0L) {
                try {
                    nativeOps.cancelConversation(conv)
                } catch (_: Throwable) {
                }
            }
        }
    }

    private fun cancelConversationLocked(targetHandle: Long) {
        if (targetHandle == 0L) return
        synchronized(CONVERSATION_LOCK) {
            if (ACTIVE_CONVERSATION_HANDLE.get() == targetHandle) {
                try {
                    nativeOps.cancelConversation(targetHandle)
                } catch (_: Throwable) {
                }
            }
        }
    }

    private fun awaitCallbackDrainAfterCancel(convHandle: Long, latch: CountDownLatch): Boolean {
        val wasInterrupted = Thread.interrupted()
        try {
            // Re-issue cancel and wait up to 60s so native C++ SendMessageAsync exits cleanly
            // before deleting Conversation / releasing INFERENCE_LOCK (prevents native UAF/SIGSEGV).
            for (attempt in 0 until 60) {
                cancelConversationLocked(convHandle)
                try {
                    if (latch.await(1_000L, TimeUnit.MILLISECONDS)) {
                        return true
                    }
                } catch (_: InterruptedException) {
                    // Preserve interruption only after drain completes.
                }
            }
            return latch.count == 0L
        } finally {
            if (wasInterrupted) {
                Thread.currentThread().interrupt()
            }
        }
    }

    private val DEFERRED_CLEANUP_LOCK = Any()
    private val DEFERRED_CONVS_BY_ENGINE = HashMap<Long, Int>()
    private val DEFERRED_ENGINE_DELETES = HashSet<Long>()

    private fun registerDeferredConversation(enginePtr: Long) {
        if (enginePtr == 0L) return
        synchronized(DEFERRED_CLEANUP_LOCK) {
            DEFERRED_CONVS_BY_ENGINE[enginePtr] = (DEFERRED_CONVS_BY_ENGINE[enginePtr] ?: 0) + 1
        }
    }

    private fun completeDeferredConversation(enginePtr: Long) {
        if (enginePtr == 0L) return
        val shouldDeleteEngine = synchronized(DEFERRED_CLEANUP_LOCK) {
            val next = (DEFERRED_CONVS_BY_ENGINE[enginePtr] ?: 1) - 1
            if (next <= 0) {
                DEFERRED_CONVS_BY_ENGINE.remove(enginePtr)
                DEFERRED_ENGINE_DELETES.remove(enginePtr)
            } else {
                DEFERRED_CONVS_BY_ENGINE[enginePtr] = next
                false
            }
        }
        if (shouldDeleteEngine) {
            try {
                nativeOps.deleteEngine(enginePtr)
            } catch (_: Throwable) {
            }
        }
    }

    private fun scheduleDeferredConversationDelete(enginePtr: Long, convHandle: Long) {
        if (convHandle == 0L) return
        Thread({
            try {
                nativeOps.deleteConversation(convHandle)
            } catch (_: Throwable) {
            } finally {
                completeDeferredConversation(enginePtr)
            }
        }, "AgyLiteRtConvCleanup").apply {
            isDaemon = true
            start()
        }
    }

    /**
     * Runs one streaming LiteRT-LM chat turn using an OpenAI-style preface array,
     * tools schema array, and final message JSON.
     */
    @JvmStatic
    fun runConversationTurn(
        prefaceMessagesJson: String,
        toolsJson: String,
        finalMessageJson: String,
        samplerConfig: SamplerConfig,
        thinkingConfig: ThinkingConfig?,
        maxOutputTokens: Int,
        cancelled: AtomicBoolean,
        listener: StreamListener
    ) {
        synchronized(INFERENCE_LOCK) {
            val eng = engineHandle
            if (eng == 0L || engineUnloading) {
                listener.onError("LiteRT-LM engine is not loaded.")
                return
            }

            var convHandle = 0L
            var asyncDispatched = false
            val latch = CountDownLatch(1)
            val callbackFinished = AtomicBoolean(false)
            val deferredDeleteRequested = AtomicBoolean(false)
            val deferredDeleteStarted = AtomicBoolean(false)
            try {
                convHandle = nativeOps.createConversation(
                    enginePointer = eng,
                    samplerConfig = samplerConfig,
                    prefaceMessagesJson = prefaceMessagesJson,
                    toolsJson = toolsJson,
                    maxOutputTokens = maxOutputTokens,
                    thinkingConfig = thinkingConfig
                )
                if (convHandle == 0L) {
                    listener.onError("Failed to create LiteRT-LM conversation session.")
                    return
                }
                val handleForCallbacks = convHandle
                synchronized(CONVERSATION_LOCK) {
                    ACTIVE_CONVERSATION_HANDLE.set(convHandle)
                }
                if (cancelled.get() || engineUnloading) {
                    listener.onDone()
                    return
                }

                val callbackError = AtomicReference<String?>(null)
                val callback = object : LiteRtLmJni.JniMessageCallback {
                    override fun onMessage(messageJsonString: String) {
                        if (cancelled.get() || engineUnloading) {
                            cancelConversationLocked(handleForCallbacks)
                            return
                        }
                        listener.onMessageJson(messageJsonString)
                        if (cancelled.get() || engineUnloading) {
                            cancelConversationLocked(handleForCallbacks)
                        }
                    }

                    override fun onDone() {
                        callbackFinished.set(true)
                        latch.countDown()
                        if (deferredDeleteRequested.get() && deferredDeleteStarted.compareAndSet(false, true)) {
                            scheduleDeferredConversationDelete(eng, handleForCallbacks)
                        }
                    }

                    override fun onError(statusCode: Int, message: String) {
                        if (!cancelled.get() && !engineUnloading) {
                            callbackError.set(
                                if (message.isNotBlank()) message else "LiteRT-LM inference error (code=$statusCode)"
                            )
                        }
                        callbackFinished.set(true)
                        latch.countDown()
                        if (deferredDeleteRequested.get() && deferredDeleteStarted.compareAndSet(false, true)) {
                            scheduleDeferredConversationDelete(eng, handleForCallbacks)
                        }
                    }
                }

                nativeOps.sendMessageAsync(
                    conversationPointer = convHandle,
                    finalMessageJson = finalMessageJson,
                    callback = callback,
                    maxOutputTokens = maxOutputTokens,
                    thinkingConfig = thinkingConfig
                )
                asyncDispatched = true
                if (cancelled.get() || engineUnloading) {
                    cancelConversationLocked(convHandle)
                }

                val finished = try {
                    latch.await(STREAM_TIMEOUT_MIN, TimeUnit.MINUTES)
                } catch (_: InterruptedException) {
                    Thread.currentThread().interrupt()
                    awaitCallbackDrainAfterCancel(convHandle, latch)
                    listener.onError("LiteRT-LM generation interrupted.")
                    return
                }
                if (!finished) {
                    awaitCallbackDrainAfterCancel(convHandle, latch)
                    listener.onError("LiteRT-LM generation timed out.")
                    return
                }
                val err = callbackError.get()
                if (err != null) {
                    listener.onError(err)
                } else {
                    listener.onDone()
                }
            } catch (t: Throwable) {
                if (convHandle != 0L) {
                    if (asyncDispatched && !callbackFinished.get()) {
                        awaitCallbackDrainAfterCancel(convHandle, latch)
                    } else {
                        cancelConversationLocked(convHandle)
                    }
                }
                listener.onError(t.message ?: t.javaClass.simpleName)
            } finally {
                // Release CONVERSATION_LOCK BEFORE deleting native Conversation so ~Conversation()
                // joining a callback thread that calls cancelConversationLocked() cannot AB-BA deadlock.
                synchronized(CONVERSATION_LOCK) {
                    ACTIVE_CONVERSATION_HANDLE.compareAndSet(convHandle, 0L)
                }
                if (convHandle != 0L) {
                    if (!asyncDispatched || callbackFinished.get() || latch.count == 0L) {
                        try {
                            nativeOps.deleteConversation(convHandle)
                        } catch (_: Throwable) {
                        }
                    } else {
                        registerDeferredConversation(eng)
                        deferredDeleteRequested.set(true)
                        if (callbackFinished.get() && deferredDeleteStarted.compareAndSet(false, true)) {
                            try {
                                nativeOps.deleteConversation(convHandle)
                            } catch (_: Throwable) {
                            } finally {
                                completeDeferredConversation(eng)
                            }
                        } else {
                            safeLogW("LiteRT-LM callback did not finish within cancel drain; deferring native conversation delete")
                        }
                    }
                }
            }
        }
    }

    @JvmStatic
    internal fun normalizeLiteRtRequestedBackend(backend: String?): String {
        val norm = backend?.trim()?.lowercase(Locale.US) ?: ""
        return when (norm) {
            "npu" -> "npu"
            "vulkan", "opencl", "gpu" -> "gpu"
            "cpu" -> "cpu"
            else -> "npu"
        }
    }

    @TargetApi(Build.VERSION_CODES.O)
    private object NioApi26 {
        fun createSymbolicLink(linkFile: File, modelFile: File): Boolean {
            return try {
                java.nio.file.Files.createSymbolicLink(linkFile.toPath(), modelFile.toPath())
                linkFile.exists()
            } catch (_: Throwable) {
                false
            }
        }

        fun isSymbolicLink(file: File): Boolean =
            java.nio.file.Files.isSymbolicLink(file.toPath())
    }

    /** JVM unit-test fallback: Android stubs report SDK_INT 0, where NIO is present. */
    private object JvmNio {
        fun createSymbolicLink(linkFile: File, modelFile: File): Boolean {
            return try {
                val pathClass = Class.forName("java.nio.file.Path")
                val linkPath = File::class.java.getMethod("toPath").invoke(linkFile)
                val targetPath = File::class.java.getMethod("toPath").invoke(modelFile)
                Class.forName("java.nio.file.Files")
                    .getMethod("createSymbolicLink", pathClass, pathClass, Class.forName("[Ljava.nio.file.attribute.FileAttribute;"))
                    .invoke(null, linkPath, targetPath, java.lang.reflect.Array.newInstance(Class.forName("java.nio.file.attribute.FileAttribute"), 0))
                linkFile.exists()
            } catch (_: Throwable) {
                false
            }
        }

        fun isSymbolicLink(file: File): Boolean {
            return try {
                val path = File::class.java.getMethod("toPath").invoke(file)
                Class.forName("java.nio.file.Files")
                    .getMethod("isSymbolicLink", Class.forName("java.nio.file.Path"))
                    .invoke(null, path) as Boolean
            } catch (_: Throwable) {
                false
            }
        }
    }
}

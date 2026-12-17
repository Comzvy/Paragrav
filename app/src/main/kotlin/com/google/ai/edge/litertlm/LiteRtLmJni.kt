package com.google.ai.edge.litertlm

/**
 * Zero-dependency Kotlin JNI bindings matching Google AI Edge LiteRT-LM Android 0.20.1
 * (`liblitertlm_jni.so` + `libLiteRt.so`).
 *
 * Unlike the Maven AAR wrapper, this binding does NOT eagerly invoke `System.loadLibrary`
 * during class initialization and has zero Gson / Coroutines / Kotlin-Reflect / AndroidX
 * dependencies so it compiles cleanly under both standalone `agy-build` and Gradle while
 * loading official ARM64 `.so` libraries on-demand from `$HOME/litert_runtime/lib/`.
 */
object NativeLibraryLoader {
    external fun nativeCheckLoaded()
}

class LiteRtLmJniException(message: String) : RuntimeException(message)

data class SamplerConfig(
    val topK: Int = 40,
    val topP: Double = 0.95,
    val temperature: Double = 0.7,
    val seed: Int = 0
)

data class ThinkingConfig(
    val enableThinking: Boolean = false,
    val thinkingTokenBudget: Int = 0
)

data class RepetitionPenaltyConfig(
    val repetitionPenalty: Float? = null,
    val presencePenalty: Float? = null,
    val frequencyPenalty: Float? = null,
    val windowSize: Int? = null
)

data class NoRepeatNgramConfig(
    val noRepeatNgramSize: Int? = null,
    val windowSize: Int? = null
)

sealed class InputData {
    data class Text(val text: String) : InputData()
    data class Image(val bytes: ByteArray) : InputData()
    data class Audio(val bytes: ByteArray) : InputData()
}

data class BenchmarkInfo(
    val initTimeInSecond: Double,
    val timeToFirstTokenInSecond: Double,
    val lastPrefillTokenCount: Int,
    val lastDecodeTokenCount: Int,
    val lastPrefillTokensPerSecond: Double,
    val lastDecodeTokensPerSecond: Double,
    val markDurationsInSecond: Map<String, Double>,
    val maxNumTokens: Int
)

class EmbeddingResponse(val embedding: FloatArray)

object LiteRtLmJni {

    interface JniMessageCallback {
        fun onMessage(messageJsonString: String)
        fun onDone()
        fun onError(statusCode: Int, message: String)
    }

    interface JniInferenceCallback {
        fun onNext(response: String)
        fun onDone()
        fun onError(statusCode: Int, message: String)
    }

    external fun nativeCreateEngine(
        modelPath: String,
        backend: String,
        visionBackend: String,
        audioBackend: String,
        maxNumTokens: Int,
        maxNumImages: Int,
        cacheDir: String,
        enableBenchmark: Boolean,
        enableSpeculativeDecoding: Boolean?,
        npuLibraryDir: String,
        visionNpuLibraryDir: String,
        audioNpuLibraryDir: String,
        numOfThreads: Int,
        audioNumOfThreads: Int,
        visualTokenBudget: Int,
        activationDataType: Int,
        enableYnnpack: Boolean?,
        speculativeDecodingMode: Int?,
        speculativeDecodingLenience: Float?,
        gpuUseIrModel: Boolean?,
        enableNeonForNpuGreedySampling: Boolean?,
        useHwMaskingForNpu: Boolean?,
        useHwCacheUpdateForNpu: Boolean?,
        useHwPleForNpu: Boolean?
    ): Long

    external fun nativeDeleteEngine(enginePointer: Long)

    external fun nativeCreateSession(
        enginePointer: Long,
        samplerConfig: SamplerConfig?,
        loraPath: String?,
        audioLoraPath: String?,
        enableSpeculativeDecoding: Boolean?,
        speculativeDecodingMode: Int?,
        speculativeDecodingLenience: Float?
    ): Long

    external fun nativeDeleteSession(sessionPointer: Long)

    external fun nativeCloneSession(sessionPointer: Long): Long

    external fun nativeRunPrefill(sessionPointer: Long, inputData: Array<InputData>)

    external fun nativeRunDecode(sessionPointer: Long): String

    external fun nativeGenerateContent(sessionPointer: Long, inputData: Array<InputData>): String

    external fun nativeGenerateContentStream(
        sessionPointer: Long,
        inputData: Array<InputData>,
        callback: JniInferenceCallback
    )

    external fun nativeCancelProcess(sessionPointer: Long)

    external fun nativeCreateConversation(
        enginePointer: Long,
        samplerConfig: SamplerConfig?,
        messagesJsonString: String,
        toolsDescriptionJsonString: String,
        channelsJsonString: String?,
        extraContextJsonString: String,
        enableConversationConstrainedDecoding: Boolean,
        filterChannelContentFromKvCache: Boolean?,
        chatTemplate: String?,
        loraPath: String?,
        audioLoraPath: String?,
        prefillPrefaceOnInit: Boolean,
        maxOutputToken: Int,
        thinkingConfig: ThinkingConfig?,
        enableResponseFormat: Boolean,
        enableSpeculativeDecoding: Boolean?,
        speculativeDecodingMode: Int?,
        speculativeDecodingLenience: Float?
    ): Long

    external fun nativeDeleteConversation(conversationPointer: Long)

    external fun nativeCloneConversation(conversationPointer: Long): Long

    external fun nativeSendMessageAsync(
        conversationPointer: Long,
        messageJsonString: String,
        extraContextJsonString: String,
        callback: JniMessageCallback,
        visualTokenBudget: Int?,
        repetitionPenaltyConfig: RepetitionPenaltyConfig?,
        noRepeatNgramConfig: NoRepeatNgramConfig?,
        suppressTokens: IntArray?,
        maxOutputToken: Int,
        thinkingConfig: ThinkingConfig?,
        responseFormatType: Int,
        responseFormatSchemaOrPattern: String?,
        toolChoiceType: Int,
        toolChoiceNames: Array<String>?
    )

    external fun nativeSendMessage(
        conversationPointer: Long,
        messageJsonString: String,
        extraContextJsonString: String,
        visualTokenBudget: Int?,
        repetitionPenaltyConfig: RepetitionPenaltyConfig?,
        noRepeatNgramConfig: NoRepeatNgramConfig?,
        suppressTokens: IntArray?,
        maxOutputToken: Int,
        thinkingConfig: ThinkingConfig?,
        responseFormatType: Int,
        responseFormatSchemaOrPattern: String?,
        toolChoiceType: Int,
        toolChoiceNames: Array<String>?
    ): String

    external fun nativeConversationCancelProcess(conversationPointer: Long)

    external fun nativeConversationGetBenchmarkInfo(conversationPointer: Long): BenchmarkInfo

    external fun nativeConversationGetTokenCount(conversationPointer: Long): Int

    external fun nativeConversationRenderMessageIntoString(
        conversationPointer: Long,
        messageJsonString: String,
        extraContextJsonString: String
    ): String

    external fun nativeConversationRenderPrefaceIntoString(conversationPointer: Long): String

    external fun nativeSetMinLogSeverity(minLogSeverity: Int)

    external fun nativeCreateModelInfo(modelPath: String): Long

    external fun nativeDeleteModelInfo(modelInfoPointer: Long)

    external fun nativeHasSpeculativeDecodingSupport(modelInfoPointer: Long): Boolean

    external fun nativeSupportsThinking(modelInfoPointer: Long): Boolean

    external fun nativeSupportsFunctionCalling(modelInfoPointer: Long): Boolean

    external fun nativeSamplerType(modelInfoPointer: Long): Int

    external fun nativeSamplerTemp(modelInfoPointer: Long): Float

    external fun nativeSamplerTopK(modelInfoPointer: Long): Int

    external fun nativeSamplerTopP(modelInfoPointer: Long): Float

    external fun nativeSupportsInputModality(modelInfoPointer: Long, modality: Int): Boolean

    external fun nativeMaxVisionTokenBudget(modelInfoPointer: Long): Int

    external fun nativeMaxContextTokens(modelInfoPointer: Long): Int

    external fun nativeIsDynamicContext(modelInfoPointer: Long): Boolean

    external fun nativeVisionSignatureSelection(modelInfoPointer: Long): IntArray

    external fun nativeMinRuntimeVersion(modelInfoPointer: Long): String

    external fun nativeModalitySupportedBackends(modelInfoPointer: Long, modality: Int): IntArray

    external fun nativeModalityNpuBrand(modelInfoPointer: Long, modality: Int): Int

    external fun nativeModalitySocName(modelInfoPointer: Long, modality: Int): String

    external fun nativeModelType(modelInfoPointer: Long): Int
}

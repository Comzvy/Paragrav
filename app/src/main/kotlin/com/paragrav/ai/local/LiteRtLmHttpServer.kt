package com.paragrav.ai.local

import com.google.ai.edge.litertlm.SamplerConfig
import com.google.ai.edge.litertlm.ThinkingConfig
import org.json.JSONArray
import org.json.JSONObject
import java.io.BufferedInputStream
import java.io.ByteArrayOutputStream
import java.io.IOException
import java.io.InputStream
import java.io.OutputStream
import java.net.InetAddress
import java.net.InetSocketAddress
import java.net.ServerSocket
import java.net.Socket
import java.nio.charset.StandardCharsets
import java.security.MessageDigest
import java.util.Collections
import java.util.Locale
import java.util.UUID
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.LinkedBlockingQueue
import java.util.concurrent.RejectedExecutionException
import java.util.concurrent.Semaphore
import java.util.concurrent.ThreadFactory
import java.util.concurrent.ThreadPoolExecutor
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicInteger

/**
 * Lightweight, zero-dependency loopback (`127.0.0.1`) OpenAI-compatible HTTP/1.1 bridge
 * serving `/health`, `/props`, `/v1/models`, and `/v1/chat/completions` (streaming SSE
 * and non-streaming JSON) backed by [LiteRtLmEngineHost].
 *
 * Allows `CloudCodeHybridProxy`, `AiModelManager`, and `GeminiWireTranslator` to chat
 * seamlessly with `.litertlm` / `.litert` models on NPU/GPU/CPU with identical protocol
 * semantics as `llama-server`.
 */
class LiteRtLmHttpServer(
    private val port: Int,
    private val modelIdProvider: () -> String,
    private val contextSizeProvider: () -> Int,
    private val reasoningBudgetProvider: () -> Int,
    private val backend: InferenceBackend = DefaultEngineBackend,
    private val authToken: String? = null
) {

    interface InferenceBackend {
        fun isReady(): Boolean
        fun cancelActiveInference() {}
        fun runTurn(
            prefaceMessagesJson: String,
            toolsJson: String,
            finalMessageJson: String,
            samplerConfig: SamplerConfig,
            thinkingConfig: ThinkingConfig?,
            maxOutputTokens: Int,
            cancelled: AtomicBoolean,
            listener: LiteRtLmEngineHost.StreamListener
        )
    }

    object DefaultEngineBackend : InferenceBackend {
        override fun isReady(): Boolean = LiteRtLmEngineHost.isEngineLoaded()

        override fun cancelActiveInference() {
            LiteRtLmEngineHost.cancelActiveInference()
        }

        override fun runTurn(
            prefaceMessagesJson: String,
            toolsJson: String,
            finalMessageJson: String,
            samplerConfig: SamplerConfig,
            thinkingConfig: ThinkingConfig?,
            maxOutputTokens: Int,
            cancelled: AtomicBoolean,
            listener: LiteRtLmEngineHost.StreamListener
        ) {
            LiteRtLmEngineHost.runConversationTurn(
                prefaceMessagesJson = prefaceMessagesJson,
                toolsJson = toolsJson,
                finalMessageJson = finalMessageJson,
                samplerConfig = samplerConfig,
                thinkingConfig = thinkingConfig,
                maxOutputTokens = maxOutputTokens,
                cancelled = cancelled,
                listener = listener
            )
        }
    }

    data class TranslatedChatRequest(
        val prefaceMessagesJson: String,
        val toolsJson: String,
        val finalMessageJson: String,
        val samplerConfig: SamplerConfig,
        val thinkingConfig: ThinkingConfig?,
        val maxOutputTokens: Int,
        val stream: Boolean
    )

    data class ParsedLiteRtChunk(
        val textDelta: String,
        val thinkingDelta: String,
        val toolCalls: JSONArray?
    )

    private val running = AtomicBoolean(false)
    @Volatile private var serverSocket: ServerSocket? = null
    @Volatile private var acceptThread: Thread? = null
    private val activeClients: MutableSet<Socket> = Collections.newSetFromMap(ConcurrentHashMap<Socket, Boolean>())
    private val workerSeq = AtomicInteger(1)
    private val inferenceSlots = Semaphore(MAX_CONCURRENT_INFERENCES)
    private val workerPool = ThreadPoolExecutor(
        4,
        16,
        30L,
        TimeUnit.SECONDS,
        LinkedBlockingQueue(32),
        ThreadFactory { r ->
            Thread(r, "AgyLiteRtHttp-${workerSeq.getAndIncrement()}").apply { isDaemon = true }
        }
    ).apply {
        allowCoreThreadTimeOut(true)
    }

    @Throws(IOException::class)
    fun start(): Int {
        if (!running.compareAndSet(false, true)) {
            return serverSocket?.localPort ?: port
        }
        val rawSock = ServerSocket()
        val sock = try {
            rawSock.apply {
                reuseAddress = true
                bind(InetSocketAddress(InetAddress.getByName("127.0.0.1"), port), 8)
            }
        } catch (e: IOException) {
            try {
                rawSock.close()
            } catch (_: IOException) {
            }
            running.set(false)
            throw e
        }
        serverSocket = sock
        val boundPort = sock.localPort
        val t = Thread({
            while (running.get()) {
                val client = try {
                    sock.accept()
                } catch (_: IOException) {
                    if (!running.get()) break
                    continue
                }
                activeClients.add(client)
                if (!running.get()) {
                    activeClients.remove(client)
                    try {
                        client.close()
                    } catch (_: IOException) {
                    }
                    break
                }
                try {
                    workerPool.execute { handleClient(client) }
                } catch (_: RejectedExecutionException) {
                    activeClients.remove(client)
                    try {
                        client.close()
                    } catch (_: IOException) {
                    }
                }
            }
        }, "AgyLiteRtHttpAccept-$boundPort")
        t.isDaemon = true
        acceptThread = t
        t.start()
        return boundPort
    }

    fun isRunning(): Boolean {
        val sock = serverSocket
        return running.get() && sock != null && !sock.isClosed
    }

    fun getBoundPort(): Int = serverSocket?.localPort ?: port

    /** Closes active HTTP client sockets without interrupting worker threads (safe before JNI engine unload). */
    fun closeActiveClients() {
        for (client in ArrayList(activeClients)) {
            try {
                client.close()
            } catch (_: IOException) {
            }
        }
    }

    fun stop() {
        running.set(false)
        val sock = serverSocket
        serverSocket = null
        val t = acceptThread
        acceptThread = null
        if (sock != null) {
            try {
                sock.close()
            } catch (_: IOException) {
            }
        }
        for (client in activeClients) {
            try {
                client.close()
            } catch (_: IOException) {
            }
        }
        activeClients.clear()
        try {
            workerPool.shutdownNow()
        } catch (_: Throwable) {
        }
        if (t != null && t !== Thread.currentThread()) {
            try {
                t.join(500L)
            } catch (_: InterruptedException) {
                Thread.currentThread().interrupt()
            }
        }
    }

    private fun handleClient(socket: Socket) {
        try {
            socket.soTimeout = 30_000
            val input = BufferedInputStream(socket.getInputStream(), 16 * 1024)
            val output = socket.getOutputStream()

            val requestLine = readAsciiLine(input) ?: return
            val parts = requestLine.trim().split(' ')
            if (parts.size < 2) {
                writeJsonResponse(output, 400, "Bad Request", "{\"error\":\"Malformed HTTP request\"}")
                return
            }
            val method = parts[0].uppercase(Locale.US)
            val rawPath = parts[1]
            val path = rawPath.substringBefore('?')

            val headers = HashMap<String, String>()
            var headerLines = 0
            var sawContentLength = false
            var contentLengthValue: String? = null
            var sawTransferEncoding = false
            while (true) {
                val hLine = readAsciiLine(input) ?: break
                if (hLine.isEmpty()) break
                if (++headerLines > 128) {
                    throw IOException("Too many HTTP headers")
                }
                val colon = hLine.indexOf(':')
                if (colon > 0) {
                    val key = hLine.substring(0, colon).trim().lowercase(Locale.US)
                    val value = hLine.substring(colon + 1).trim()
                    if (key == "content-length") {
                        if (sawContentLength && contentLengthValue != value) {
                            writeJsonResponse(output, 400, "Bad Request", "{\"error\":{\"message\":\"Conflicting Content-Length headers\"}}")
                            return
                        }
                        if (sawContentLength) {
                            writeJsonResponse(output, 400, "Bad Request", "{\"error\":{\"message\":\"Duplicate Content-Length header\"}}")
                            return
                        }
                        sawContentLength = true
                        contentLengthValue = value
                    } else if (key == "transfer-encoding") {
                        sawTransferEncoding = true
                    }
                    headers[key] = value
                }
            }

            if (sawContentLength && sawTransferEncoding) {
                writeJsonResponse(output, 400, "Bad Request", "{\"error\":{\"message\":\"Conflicting Content-Length and Transfer-Encoding\"}}")
                return
            }

            // Anti-CSRF & anti-DNS-rebinding guards: reject browser cross-origin requests and non-loopback Host headers.
            val originHdr = headers["origin"]?.trim().orEmpty()
            val secFetchSite = headers["sec-fetch-site"]?.trim()?.lowercase(Locale.US).orEmpty()
            val hostHdr = headers["host"]?.trim().orEmpty()
            if (originHdr.isNotEmpty() || secFetchSite == "cross-site" || secFetchSite == "same-site") {
                writeJsonResponse(output, 403, "Forbidden", "{\"error\":{\"message\":\"Cross-origin requests are forbidden\"}}")
                return
            }
            if (hostHdr.isNotEmpty() && !isAllowedLoopbackHost(hostHdr)) {
                writeJsonResponse(output, 403, "Forbidden", "{\"error\":{\"message\":\"Forbidden Host header\"}}")
                return
            }
            if (!isAuthorized(headers)) {
                writeJsonResponse(output, 401, "Unauthorized", "{\"error\":{\"message\":\"Unauthorized\"}}")
                return
            }

            if (method == "GET" && (path == "/health" || path == "/v1/health")) {
                if (backend.isReady()) {
                    writeJsonResponse(output, 200, "OK", "{\"status\":\"ok\",\"engine\":\"litert-lm\"}")
                } else {
                    writeJsonResponse(output, 503, "Service Unavailable", "{\"status\":\"loading\",\"engine\":\"litert-lm\"}")
                }
                return
            }

            if (method == "GET" && path == "/props") {
                val nCtx = maxOf(1024, contextSizeProvider())
                val props = JSONObject().apply {
                    put("n_ctx", nCtx)
                    put("engine", "litert-lm")
                    put("default_generation_settings", JSONObject().put("n_ctx", nCtx))
                }
                writeJsonResponse(output, 200, "OK", props.toString())
                return
            }

            if (method == "GET" && (path == "/v1/models" || path == "/models")) {
                val mid = modelIdProvider().ifEmpty { "litert-local" }
                val nCtx = maxOf(1024, contextSizeProvider())
                val resp = JSONObject().apply {
                    put("object", "list")
                    put(
                        "data",
                        JSONArray().put(
                            JSONObject().apply {
                                put("id", mid)
                                put("object", "model")
                                put("owned_by", "litert-lm")
                                put("meta", JSONObject().put("n_ctx_train", nCtx))
                            }
                        )
                    )
                }
                writeJsonResponse(output, 200, "OK", resp.toString())
                return
            }

            if (method == "POST" && (path == "/v1/chat/completions" || path == "/chat/completions")) {
                if (!backend.isReady()) {
                    writeJsonResponse(
                        output,
                        503,
                        "Service Unavailable",
                        "{\"error\":{\"message\":\"LiteRT-LM engine is not loaded.\"}}"
                    )
                    return
                }
                val bodyBytes = try {
                    readRequestBody(input, headers)
                } catch (e: IOException) {
                    writeJsonResponse(
                        output,
                        400,
                        "Bad Request",
                        JSONObject().put("error", JSONObject().put("message", e.message ?: "Invalid request body")).toString()
                    )
                    return
                }
                val reqJson = try {
                    JSONObject(String(bodyBytes, StandardCharsets.UTF_8))
                } catch (_: Exception) {
                    writeJsonResponse(
                        output,
                        400,
                        "Bad Request",
                        "{\"error\":{\"message\":\"Invalid JSON body\"}}"
                    )
                    return
                }
                if (!inferenceSlots.tryAcquire()) {
                    writeJsonResponse(
                        output,
                        503,
                        "Service Unavailable",
                        "{\"error\":{\"message\":\"LiteRT-LM inference slots busy\"}}"
                    )
                    return
                }
                try {
                    handleChatCompletion(reqJson, output)
                } finally {
                    inferenceSlots.release()
                }
                return
            }

            val notFoundBody = JSONObject()
                .put("error", JSONObject().put("message", "Not found: $path"))
                .toString()
            writeJsonResponse(output, 404, "Not Found", notFoundBody)
        } catch (_: IOException) {
        } finally {
            activeClients.remove(socket)
            try {
                socket.close()
            } catch (_: IOException) {
            }
        }
    }

    private fun handleChatCompletion(reqJson: JSONObject, output: OutputStream) {
        val translated = translateOpenAiChatRequest(reqJson, reasoningBudgetProvider())
        val completionId = "chatcmpl-litert-${UUID.randomUUID().toString().replace("-", "").take(16)}"
        val modelId = optNonNullString(reqJson, "model").trim().ifEmpty { modelIdProvider().ifEmpty { "litert-local" } }
        val createdSec = System.currentTimeMillis() / 1000L
        val cancelled = AtomicBoolean(false)
        val toolCallIndexCounter = AtomicInteger(0)
        val estPromptTokens = maxOf(
            1,
            (translated.prefaceMessagesJson.length + translated.finalMessageJson.length + translated.toolsJson.length) / 4
        )

        if (translated.stream) {
            val sseLock = Any()
            var streamClosed = false
            val header = buildString {
                append("HTTP/1.1 200 OK\r\n")
                append("Content-Type: text/event-stream; charset=utf-8\r\n")
                append("Cache-Control: no-cache\r\n")
                append("Connection: close\r\n")
                append("\r\n")
            }
            synchronized(sseLock) {
                output.write(header.toByteArray(StandardCharsets.UTF_8))
                output.flush()
            }

            val sawToolCalls = AtomicBoolean(false)
            val firstChunk = AtomicBoolean(true)
            val streamedOutChars = AtomicInteger(0)

            backend.runTurn(
                prefaceMessagesJson = translated.prefaceMessagesJson,
                toolsJson = translated.toolsJson,
                finalMessageJson = translated.finalMessageJson,
                samplerConfig = translated.samplerConfig,
                thinkingConfig = translated.thinkingConfig,
                maxOutputTokens = translated.maxOutputTokens,
                cancelled = cancelled,
                listener = object : LiteRtLmEngineHost.StreamListener {
                    override fun onMessageJson(messageJson: String) {
                        if (cancelled.get()) return
                        val parsed = parseLiteRtMessageChunk(messageJson, toolCallIndexCounter)
                        if (parsed.textDelta.isEmpty() && parsed.thinkingDelta.isEmpty() &&
                            (parsed.toolCalls == null || parsed.toolCalls.length() == 0)
                        ) {
                            return
                        }
                        streamedOutChars.addAndGet(
                            parsed.textDelta.length + parsed.thinkingDelta.length + (parsed.toolCalls?.toString()?.length ?: 0)
                        )
                        if (parsed.toolCalls != null && parsed.toolCalls.length() > 0) {
                            sawToolCalls.set(true)
                        }
                        synchronized(sseLock) {
                            if (streamClosed || cancelled.get()) return
                            val includeRole = firstChunk.compareAndSet(true, false)
                            val chunkStr = formatOpenAiSseChunk(
                                completionId = completionId,
                                createdSec = createdSec,
                                modelId = modelId,
                                includeRole = includeRole,
                                textDelta = parsed.textDelta,
                                thinkingDelta = parsed.thinkingDelta,
                                toolCalls = parsed.toolCalls,
                                finishReason = null
                            )
                            try {
                                output.write(("data: $chunkStr\n\n").toByteArray(StandardCharsets.UTF_8))
                                output.flush()
                            } catch (_: IOException) {
                                cancelled.set(true)
                                streamClosed = true
                                try {
                                    backend.cancelActiveInference()
                                } catch (_: Throwable) {
                                }
                            }
                        }
                    }

                    override fun onDone() {
                        synchronized(sseLock) {
                            if (streamClosed || cancelled.get()) return
                            streamClosed = true
                            val finish = if (sawToolCalls.get()) "tool_calls" else "stop"
                            val estOutTokens = if (streamedOutChars.get() > 0) maxOf(1, streamedOutChars.get() / 4) else 0
                            val usageObj = JSONObject().apply {
                                put("prompt_tokens", estPromptTokens)
                                put("completion_tokens", estOutTokens)
                                put("total_tokens", estPromptTokens + estOutTokens)
                            }
                            val finalChunk = formatOpenAiSseChunk(
                                completionId = completionId,
                                createdSec = createdSec,
                                modelId = modelId,
                                includeRole = false,
                                textDelta = "",
                                thinkingDelta = "",
                                toolCalls = null,
                                finishReason = finish,
                                usage = usageObj
                            )
                            try {
                                output.write(("data: $finalChunk\n\ndata: [DONE]\n\n").toByteArray(StandardCharsets.UTF_8))
                                output.flush()
                            } catch (_: IOException) {
                            }
                        }
                    }

                    override fun onError(message: String) {
                        synchronized(sseLock) {
                            if (streamClosed || cancelled.get()) return
                            streamClosed = true
                            try {
                                val errPayload = JSONObject().put(
                                    "error",
                                    JSONObject().put("message", message).put("type", "litert_lm_error")
                                )
                                output.write(("data: $errPayload\n\ndata: [DONE]\n\n").toByteArray(StandardCharsets.UTF_8))
                                output.flush()
                            } catch (_: IOException) {
                            }
                        }
                    }
                }
            )
        } else {
            val accumLock = Any()
            val contentBuilder = StringBuilder()
            val thinkingBuilder = StringBuilder()
            val allToolCalls = JSONArray()
            var errorMessage: String? = null

            backend.runTurn(
                prefaceMessagesJson = translated.prefaceMessagesJson,
                toolsJson = translated.toolsJson,
                finalMessageJson = translated.finalMessageJson,
                samplerConfig = translated.samplerConfig,
                thinkingConfig = translated.thinkingConfig,
                maxOutputTokens = translated.maxOutputTokens,
                cancelled = cancelled,
                listener = object : LiteRtLmEngineHost.StreamListener {
                    override fun onMessageJson(messageJson: String) {
                        val parsed = parseLiteRtMessageChunk(messageJson, toolCallIndexCounter)
                        synchronized(accumLock) {
                            if (errorMessage != null) return
                            val remainingChars = MAX_COMPLETION_CHARS - (contentBuilder.length + thinkingBuilder.length)
                            if (parsed.textDelta.isNotEmpty()) {
                                if (parsed.textDelta.length > remainingChars) {
                                    errorMessage = "Completion output exceeded size limit"
                                    cancelled.set(true)
                                    try { backend.cancelActiveInference() } catch (_: Throwable) {}
                                    return
                                }
                                contentBuilder.append(parsed.textDelta)
                            }
                            if (parsed.thinkingDelta.isNotEmpty()) {
                                val remAfterText = MAX_COMPLETION_CHARS - (contentBuilder.length + thinkingBuilder.length)
                                if (parsed.thinkingDelta.length > remAfterText) {
                                    errorMessage = "Completion output exceeded size limit"
                                    cancelled.set(true)
                                    try { backend.cancelActiveInference() } catch (_: Throwable) {}
                                    return
                                }
                                thinkingBuilder.append(parsed.thinkingDelta)
                            }
                            if (parsed.toolCalls != null) {
                                if (allToolCalls.length() + parsed.toolCalls.length() > MAX_COMPLETION_TOOL_CALLS) {
                                    errorMessage = "Tool call count exceeded limit"
                                    cancelled.set(true)
                                    try { backend.cancelActiveInference() } catch (_: Throwable) {}
                                    return
                                }
                                for (i in 0 until parsed.toolCalls.length()) {
                                    allToolCalls.put(parsed.toolCalls.get(i))
                                }
                            }
                        }
                    }

                    override fun onDone() {}

                    override fun onError(message: String) {
                        synchronized(accumLock) {
                            errorMessage = message
                        }
                    }
                }
            )

            val finalErr: String?
            val finalContent: String
            val finalThinking: String
            val finalToolCalls: JSONArray?
            synchronized(accumLock) {
                finalErr = errorMessage
                finalContent = contentBuilder.toString()
                finalThinking = thinkingBuilder.toString()
                finalToolCalls = if (allToolCalls.length() > 0) allToolCalls else null
            }

            if (finalErr != null) {
                val lowErr = finalErr.lowercase(Locale.US)
                val isOverflow = lowErr.contains("context") || lowErr.contains("exceed") ||
                    lowErr.contains("token limit") || lowErr.contains("too long")
                val errObj = JSONObject().put(
                    "error",
                    JSONObject().apply {
                        put("message", finalErr)
                        put("type", if (isOverflow) "exceed_context_size_error" else "litert_lm_error")
                    }
                )
                if (isOverflow) {
                    writeJsonResponse(output, 400, "Bad Request", errObj.toString())
                } else {
                    writeJsonResponse(output, 500, "Internal Server Error", errObj.toString())
                }
                return
            }

            val estOutChars = finalContent.length + finalThinking.length + (finalToolCalls?.toString()?.length ?: 0)
            val estOutTokens = if (estOutChars > 0) maxOf(1, estOutChars / 4) else 0
            val usageObj = JSONObject().apply {
                put("prompt_tokens", estPromptTokens)
                put("completion_tokens", estOutTokens)
                put("total_tokens", estPromptTokens + estOutTokens)
            }
            val respJson = formatOpenAiCompletionJson(
                completionId = completionId,
                createdSec = createdSec,
                modelId = modelId,
                content = finalContent,
                thinking = finalThinking,
                toolCalls = finalToolCalls,
                usage = usageObj
            )
            writeJsonResponse(output, 200, "OK", respJson.toString())
        }
    }

    @Throws(IOException::class)
    private fun readRequestBody(input: InputStream, headers: Map<String, String>): ByteArray {
        val maxBodyBytes = 32 * 1024 * 1024
        val te = headers["transfer-encoding"]?.lowercase(Locale.US) ?: ""
        if (te.contains("chunked")) {
            val bos = ByteArrayOutputStream()
            val buf = ByteArray(8192)
            var emptyLines = 0
            while (true) {
                val sizeLine = readAsciiLine(input) ?: throw IOException("Truncated chunked request body")
                val semi = sizeLine.indexOf(';')
                val hex = (if (semi >= 0) sizeLine.substring(0, semi) else sizeLine).trim()
                if (hex.isEmpty()) {
                    if (++emptyLines > 8) throw IOException("Too many blank lines in chunked body")
                    continue
                }
                emptyLines = 0
                val chunkSize = hex.toIntOrNull(16) ?: throw IOException("Invalid chunk size")
                if (chunkSize < 0 || chunkSize > maxBodyBytes - bos.size()) {
                    throw IOException("Request body exceeded limit")
                }
                if (chunkSize == 0) {
                    var trailers = 0
                    while (true) {
                        val trailer = readAsciiLine(input) ?: break
                        if (trailer.isEmpty()) break
                        if (++trailers > 64) throw IOException("Too many chunked trailers")
                    }
                    break
                }
                var remaining = chunkSize
                while (remaining > 0) {
                    val toRead = minOf(buf.size, remaining)
                    val n = input.read(buf, 0, toRead)
                    if (n < 0) throw IOException("Truncated chunked request body")
                    bos.write(buf, 0, n)
                    remaining -= n
                }
                readAsciiLine(input) // trailing CRLF
            }
            return bos.toByteArray()
        }
        val clRaw = headers["content-length"]?.trim().orEmpty()
        if (clRaw.isEmpty()) return ByteArray(0)
        val cl = clRaw.toIntOrNull() ?: throw IOException("Invalid Content-Length")
        if (cl == 0) return ByteArray(0)
        if (cl < 0 || cl > maxBodyBytes) throw IOException("Request body exceeded limit")
        val bos = ByteArrayOutputStream(minOf(cl, 64 * 1024))
        val buf = ByteArray(8192)
        var remaining = cl
        while (remaining > 0) {
            val toRead = minOf(buf.size, remaining)
            val n = input.read(buf, 0, toRead)
            if (n < 0) throw IOException("Truncated request body")
            bos.write(buf, 0, n)
            remaining -= n
        }
        return bos.toByteArray()
    }

    @Throws(IOException::class)
    private fun readAsciiLine(input: InputStream): String? {
        val sb = StringBuilder(128)
        var totalBytes = 0
        while (true) {
            val b = input.read()
            if (b == -1) {
                return if (totalBytes == 0) null else sb.toString()
            }
            if (b == '\n'.code) break
            if (++totalBytes > 16_384) throw IOException("HTTP header line too long")
            if (b != '\r'.code) {
                sb.append(b.toChar())
            }
        }
        return sb.toString()
    }

    private fun isAuthorized(headers: Map<String, String>): Boolean {
        val expected = authToken
        if (expected.isNullOrEmpty()) return true
        val authHdr = headers["authorization"]?.trim().orEmpty()
        val bearer = if (authHdr.regionMatches(0, "Bearer ", 0, 7, ignoreCase = true)) {
            authHdr.substring(7).trim()
        } else {
            ""
        }
        val apiKey = headers["x-api-key"]?.trim().orEmpty()
        val expectedBytes = expected.toByteArray(StandardCharsets.UTF_8)
        return (bearer.isNotEmpty() && MessageDigest.isEqual(expectedBytes, bearer.toByteArray(StandardCharsets.UTF_8))) ||
            (apiKey.isNotEmpty() && MessageDigest.isEqual(expectedBytes, apiKey.toByteArray(StandardCharsets.UTF_8)))
    }

    private fun isAllowedLoopbackHost(rawHost: String): Boolean {
        val h = rawHost.trim().lowercase(Locale.US)
        if (h.isEmpty()) return false
        val hostOnly = when {
            h.startsWith("[") -> {
                val close = h.indexOf(']')
                if (close < 0) return false
                h.substring(1, close)
            }
            h.indexOf(':') >= 0 -> {
                val first = h.indexOf(':')
                if (h.indexOf(':', first + 1) >= 0) return false
                h.substring(0, first)
            }
            else -> h
        }
        return hostOnly == "127.0.0.1" || hostOnly == "localhost" || hostOnly == "::1"
    }

    @Throws(IOException::class)
    private fun writeJsonResponse(output: OutputStream, status: Int, reason: String, body: String) {
        val bytes = body.toByteArray(StandardCharsets.UTF_8)
        val header = buildString {
            append("HTTP/1.1 ").append(status).append(' ').append(reason).append("\r\n")
            append("Content-Type: application/json; charset=utf-8\r\n")
            append("Content-Length: ").append(bytes.size).append("\r\n")
            append("Connection: close\r\n\r\n")
        }
        output.write(header.toByteArray(StandardCharsets.UTF_8))
        output.write(bytes)
        output.flush()
    }

    companion object {
        private const val MAX_CONCURRENT_INFERENCES = 4
        private const val MAX_COMPLETION_CHARS = 4 * 1024 * 1024
        private const val MAX_COMPLETION_TOOL_CALLS = 128

        /**
         * Translates an OpenAI `/v1/chat/completions` JSON request into LiteRT-LM's
         * `(prefaceMessagesJson, toolsJson, finalMessageJson, samplerConfig, thinkingConfig, maxOutputTokens, stream)`.
         */
        @JvmStatic
        fun translateOpenAiChatRequest(
            reqJson: JSONObject,
            defaultReasoningBudget: Int = 0
        ): TranslatedChatRequest {
            val rawMessages = reqJson.optJSONArray("messages") ?: JSONArray()
            val normalizedMessages = ArrayList<JSONObject>(rawMessages.length())
            for (i in 0 until rawMessages.length()) {
                val msg = rawMessages.optJSONObject(i) ?: continue
                normalizedMessages.add(convertOpenAiMessageToLiteRt(msg))
            }

            // LiteRT-LM conversation takes initial/preface messages on createConversation()
            // and the final turn message on sendMessageAsync().
            val prefaceArr = JSONArray()
            val finalMsg: JSONObject
            if (normalizedMessages.isEmpty()) {
                finalMsg = JSONObject().apply {
                    put("role", "user")
                    put("content", JSONArray().put(JSONObject().put("type", "text").put("text", "")))
                }
            } else {
                val lastIdx = normalizedMessages.lastIndex
                val lastRole = normalizedMessages[lastIdx].optString("role", "user")
                if (lastRole == "user" || lastRole == "tool") {
                    for (i in 0 until lastIdx) {
                        prefaceArr.put(normalizedMessages[i])
                    }
                    finalMsg = normalizedMessages[lastIdx]
                } else {
                    for (m in normalizedMessages) {
                        prefaceArr.put(m)
                    }
                    finalMsg = JSONObject().apply {
                        put("role", "user")
                        put("content", JSONArray().put(JSONObject().put("type", "text").put("text", "Continue.")))
                    }
                }
            }

            // Tools array in OpenAI format matches LiteRT-LM's toolsDescriptionJsonString
            val toolsArr = JSONArray()
            val rawTools = reqJson.optJSONArray("tools")
            if (rawTools != null) {
                for (i in 0 until rawTools.length()) {
                    val t = rawTools.optJSONObject(i) ?: continue
                    if ("function" == t.optString("type", "function") && t.has("function")) {
                        toolsArr.put(t)
                    }
                }
            }

            val temp = reqJson.optDouble("temperature", 0.7).let {
                if (it.isNaN() || it < 0.0) 0.7 else minOf(2.0, it)
            }
            val topP = reqJson.optDouble("top_p", 0.95).let {
                if (it.isNaN() || it <= 0.0) 0.95 else minOf(1.0, it)
            }
            val topK = reqJson.optInt("top_k", 40).let { if (it <= 0) 40 else it }
            val seed = reqJson.optInt("seed", 0)
            val maxTokens = reqJson.optInt("max_completion_tokens", reqJson.optInt("max_tokens", -1))

            val reqEffort = optNonNullString(reqJson, "reasoning_effort").trim().lowercase(Locale.US)
                .ifEmpty { reqJson.optJSONObject("reasoning")?.optString("effort", "")?.trim()?.lowercase(Locale.US).orEmpty() }
            val thinkingCfg = if (reqEffort == "none" || defaultReasoningBudget == 0) {
                ThinkingConfig(enableThinking = false, thinkingTokenBudget = 0)
            } else {
                ThinkingConfig(
                    enableThinking = true,
                    thinkingTokenBudget = if (defaultReasoningBudget > 0) defaultReasoningBudget else -1
                )
            }

            return TranslatedChatRequest(
                prefaceMessagesJson = prefaceArr.toString(),
                toolsJson = toolsArr.toString(),
                finalMessageJson = finalMsg.toString(),
                samplerConfig = SamplerConfig(topK = topK, topP = topP, temperature = temp, seed = seed),
                thinkingConfig = thinkingCfg,
                maxOutputTokens = maxTokens,
                stream = reqJson.optBoolean("stream", false)
            )
        }

        private fun convertOpenAiMessageToLiteRt(msg: JSONObject): JSONObject {
            val rawRole = msg.optString("role", "user").trim().lowercase(Locale.US)
            val role = when (rawRole) {
                "system", "developer" -> "system"
                "assistant", "model" -> "assistant"
                "tool", "function" -> "tool"
                else -> "user"
            }
            val out = JSONObject()
            out.put("role", role)

            if (role == "tool") {
                val toolName = optNonNullString(msg, "name").ifBlank {
                    optNonNullString(msg, "tool_call_id", "tool")
                }.ifBlank { "tool" }
                val rawContent = extractPlainTextFromContent(msg.opt("content"))
                val responseVal: Any = try {
                    val trimmed = rawContent.trim()
                    when {
                        trimmed.startsWith("{") -> JSONObject(trimmed)
                        trimmed.startsWith("[") -> JSONArray(trimmed)
                        else -> JSONObject().put("result", rawContent)
                    }
                } catch (_: Exception) {
                    JSONObject().put("result", rawContent)
                }
                val part = JSONObject().apply {
                    put("type", "tool_response")
                    put("name", toolName)
                    put("response", responseVal)
                }
                out.put("content", JSONArray().put(part))
                return out
            }

            val contentArr = JSONArray()
            val rawContent = msg.opt("content")
            if (rawContent is String) {
                if (rawContent.isNotEmpty()) {
                    contentArr.put(JSONObject().put("type", "text").put("text", rawContent))
                }
            } else if (rawContent is JSONArray) {
                for (i in 0 until rawContent.length()) {
                    val part = rawContent.optJSONObject(i) ?: continue
                    val pType = part.optString("type", "")
                    if (pType == "text") {
                        val txt = part.optString("text", "")
                        if (txt.isNotEmpty()) {
                            contentArr.put(JSONObject().put("type", "text").put("text", txt))
                        }
                    }
                }
            }
            if (contentArr.length() > 0) {
                out.put("content", contentArr)
            }

            val rawToolCalls = msg.optJSONArray("tool_calls")
            if (rawToolCalls != null && rawToolCalls.length() > 0) {
                val tcArr = JSONArray()
                for (i in 0 until rawToolCalls.length()) {
                    val tc = rawToolCalls.optJSONObject(i) ?: continue
                    val fn = tc.optJSONObject("function") ?: continue
                    val name = fn.optString("name", "")
                    val rawArgs = fn.opt("arguments")
                    val argsObj = when (rawArgs) {
                        is JSONObject -> rawArgs
                        is String -> try {
                            JSONObject(rawArgs.ifBlank { "{}" })
                        } catch (_: Exception) {
                            JSONObject()
                        }
                        else -> JSONObject()
                    }
                    tcArr.put(
                        JSONObject().apply {
                            put("type", "function")
                            put("function", JSONObject().put("name", name).put("arguments", argsObj))
                        }
                    )
                }
                if (tcArr.length() > 0) {
                    out.put("tool_calls", tcArr)
                }
            }

            if (!out.has("content") && !out.has("tool_calls")) {
                out.put("content", JSONArray().put(JSONObject().put("type", "text").put("text", "")))
            }
            return out
        }

        private fun optNonNullString(obj: JSONObject, key: String, fallback: String = ""): String {
            return if (obj.isNull(key)) fallback else obj.optString(key, fallback)
        }

        private fun extractPlainTextFromContent(rawContent: Any?): String {
            if (rawContent == null || rawContent === JSONObject.NULL) return ""
            if (rawContent is String) return rawContent
            if (rawContent is JSONArray) {
                val sb = StringBuilder()
                for (i in 0 until rawContent.length()) {
                    val part = rawContent.optJSONObject(i) ?: continue
                    if (optNonNullString(part, "type") == "text") {
                        sb.append(optNonNullString(part, "text"))
                    }
                }
                return sb.toString()
            }
            return rawContent.toString()
        }

        /**
         * Parses an incremental JSON message string emitted by LiteRT-LM's `JniMessageCallback.onMessage`.
         */
        @JvmStatic
        fun parseLiteRtMessageChunk(messageJsonString: String?): ParsedLiteRtChunk =
            parseLiteRtMessageChunk(messageJsonString, null)

        @JvmStatic
        fun parseLiteRtMessageChunk(
            messageJsonString: String?,
            toolCallIndexCounter: AtomicInteger?
        ): ParsedLiteRtChunk {
            if (messageJsonString.isNullOrBlank()) {
                return ParsedLiteRtChunk("", "", null)
            }
            return try {
                val obj = JSONObject(messageJsonString)
                val textSb = StringBuilder()
                val content = obj.opt("content")
                if (content is JSONArray) {
                    for (i in 0 until content.length()) {
                        val item = content.optJSONObject(i) ?: continue
                        if (optNonNullString(item, "type", "text") == "text") {
                            textSb.append(optNonNullString(item, "text"))
                        }
                    }
                } else if (content is String) {
                    textSb.append(content)
                }

                val thinkingSb = StringBuilder()
                val channels = obj.optJSONObject("channels")
                if (channels != null) {
                    val thought = optNonNullString(channels, "thought")
                    if (thought.isNotEmpty()) thinkingSb.append(thought)
                    val thinking = optNonNullString(channels, "thinking")
                    if (thinking.isNotEmpty()) thinkingSb.append(thinking)
                }

                var openAiToolCalls: JSONArray? = null
                val rawTc = obj.optJSONArray("tool_calls")
                if (rawTc != null && rawTc.length() > 0) {
                    openAiToolCalls = JSONArray()
                    for (i in 0 until rawTc.length()) {
                        val tc = rawTc.optJSONObject(i) ?: continue
                        val fn = tc.optJSONObject("function") ?: continue
                        val fnName = optNonNullString(fn, "name")
                        val argsVal = fn.opt("arguments")
                        val argsStr = when {
                            argsVal == null || argsVal === JSONObject.NULL -> "{}"
                            argsVal is String -> argsVal
                            argsVal is JSONObject -> argsVal.toString()
                            else -> argsVal.toString()
                        }
                        val outIdx = toolCallIndexCounter?.getAndIncrement() ?: i
                        openAiToolCalls.put(
                            JSONObject().apply {
                                put("index", outIdx)
                                put("id", "call_litert_${outIdx}_${System.nanoTime() and 0xFFFF}")
                                put("type", "function")
                                put("function", JSONObject().put("name", fnName).put("arguments", argsStr))
                            }
                        )
                    }
                }

                ParsedLiteRtChunk(textSb.toString(), thinkingSb.toString(), openAiToolCalls)
            } catch (_: Exception) {
                ParsedLiteRtChunk("", "", null)
            }
        }

        @JvmStatic
        @JvmOverloads
        fun formatOpenAiSseChunk(
            completionId: String,
            createdSec: Long,
            modelId: String,
            includeRole: Boolean,
            textDelta: String,
            thinkingDelta: String,
            toolCalls: JSONArray?,
            finishReason: String?,
            usage: JSONObject? = null
        ): String {
            val delta = JSONObject()
            if (includeRole) {
                delta.put("role", "assistant")
            }
            if (textDelta.isNotEmpty()) {
                delta.put("content", textDelta)
            }
            if (thinkingDelta.isNotEmpty()) {
                delta.put("reasoning_content", thinkingDelta)
            }
            if (toolCalls != null && toolCalls.length() > 0) {
                delta.put("tool_calls", toolCalls)
            }
            val choice = JSONObject().apply {
                put("index", 0)
                put("delta", delta)
                put("finish_reason", finishReason ?: JSONObject.NULL)
            }
            val root = JSONObject().apply {
                put("id", completionId)
                put("object", "chat.completion.chunk")
                put("created", createdSec)
                put("model", modelId)
                put("choices", JSONArray().put(choice))
                if (usage != null) {
                    put("usage", usage)
                }
            }
            return root.toString()
        }

        @JvmStatic
        @JvmOverloads
        fun formatOpenAiCompletionJson(
            completionId: String,
            createdSec: Long,
            modelId: String,
            content: String,
            thinking: String,
            toolCalls: JSONArray?,
            usage: JSONObject? = null
        ): JSONObject {
            val msg = JSONObject().apply {
                put("role", "assistant")
                put("content", content)
                if (thinking.isNotEmpty()) {
                    put("reasoning_content", thinking)
                }
                if (toolCalls != null && toolCalls.length() > 0) {
                    put("tool_calls", toolCalls)
                }
            }
            val finish = if (toolCalls != null && toolCalls.length() > 0) "tool_calls" else "stop"
            val choice = JSONObject().apply {
                put("index", 0)
                put("message", msg)
                put("finish_reason", finish)
            }
            return JSONObject().apply {
                put("id", completionId)
                put("object", "chat.completion")
                put("created", createdSec)
                put("model", modelId)
                put("choices", JSONArray().put(choice))
                if (usage != null) {
                    put("usage", usage)
                }
            }
        }
    }
}

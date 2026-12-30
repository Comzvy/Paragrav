package com.paragrav.gateway

import android.content.Context
import android.system.Os
import android.util.Base64
import android.util.Log
import com.paragrav.ai.AiModelManager
import com.paragrav.ai.CloudCodeHybridProxy
import com.paragrav.core.CoreServerService
import com.paragrav.core.WakeLockHolder
import com.paragrav.log.CommandHistory
import com.paragrav.log.CrashRecorder
import com.paragrav.log.LogRingBuffer
import com.paragrav.util.AtomicFileWriter
import org.json.JSONArray
import org.json.JSONException
import org.json.JSONObject
import java.io.BufferedInputStream
import java.io.ByteArrayOutputStream
import java.io.File
import java.io.FileInputStream
import java.io.FileOutputStream
import java.io.IOException
import java.io.InputStream
import java.io.OutputStream
import java.net.InetAddress
import java.net.InetSocketAddress
import java.net.ServerSocket
import java.net.Socket
import java.nio.charset.StandardCharsets
import java.security.MessageDigest
import java.security.SecureRandom
import java.util.Arrays
import java.util.Collections
import java.util.Locale
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.CountDownLatch
import java.util.concurrent.ExecutorService
import java.util.concurrent.LinkedBlockingQueue
import java.util.concurrent.RejectedExecutionException
import java.util.concurrent.RejectedExecutionHandler
import java.util.concurrent.Semaphore
import java.util.concurrent.SynchronousQueue
import java.util.concurrent.ThreadFactory
import java.util.concurrent.ThreadPoolExecutor
import java.util.concurrent.TimeUnit

/**
 * Lightweight embedded HTTP Server listening strictly on 127.0.0.1:45260.
 * Zero external dependencies; exposes the Android System Gateway to the Linux/agent layer.
 */
class SystemGatewayServer {

    private val context: Context?
    private val filesDir: File?
    private val gatewayToken: String

    /**
     * Token published in `logs/gateway.token` (0600) and required on every
     * route, including CONNECT and absolute-URI proxying. `null` until [start] has successfully
     * published it: while `null` every gated request is rejected (fail-closed)
     * instead of being allowed through.
     */
    @Volatile
    private var publishedGatewayToken: String? = null

    @Volatile
    private var port: Int

    private val dispatcher: GatewayDispatcher?
    private val logBuffer: LogRingBuffer?

    private val executor: ExecutorService = createBoundedExecutor()
    private val tunnelPumpExecutor: ExecutorService = createTunnelPumpExecutor()
    private val connectTunnelSlots: Semaphore = Semaphore(MAX_CONCURRENT_CONNECT_TUNNELS)

    @Volatile
    private var running = false

    @Volatile
    private var ready = false

    @Volatile
    private var serverSocket: ServerSocket? = null

    private val activeSockets: MutableSet<Socket> = Collections.newSetFromMap(ConcurrentHashMap())

    private var acceptThread: Thread? = null

    constructor(context: Context?, logBuffer: LogRingBuffer?) : this(context, logBuffer, DEFAULT_PORT)

    constructor(context: Context?, logBuffer: LogRingBuffer?, port: Int) {
        this.context = context
        this.filesDir = context?.filesDir
        this.gatewayToken = generateHexToken(32)
        this.port = port
        this.logBuffer = logBuffer
        this.dispatcher = if (context != null) GatewayDispatcher(context, logBuffer) else null
    }

    /** Constructor for unit testing without an Android Context. */
    constructor(
        filesDir: File?,
        logBuffer: LogRingBuffer?,
        dispatcher: GatewayDispatcher?,
        port: Int,
    ) {
        this.context = null
        this.filesDir = filesDir
        this.gatewayToken = generateHexToken(32)
        this.port = port
        this.logBuffer = logBuffer
        this.dispatcher = dispatcher
    }

    fun getPort(): Int = port

    fun isReady(): Boolean = ready

    fun getGatewayToken(): String = gatewayToken

    @Throws(IOException::class)
    private fun bindLoopbackSocket(preferredPort: Int): ServerSocket {
        val loopback = InetAddress.getByName("127.0.0.1")
        val candidates = buildBindPortCandidates(preferredPort)
        var lastError: IOException? = null
        for (i in candidates.indices) {
            val candidate = candidates[i]
            val socket = ServerSocket()
            try {
                socket.reuseAddress = true
                socket.bind(InetSocketAddress(loopback, candidate), 50)
                return socket
            } catch (e: IOException) {
                lastError = e
                try {
                    socket.close()
                } catch (_: IOException) {
                }
                if (i + 1 < candidates.size) {
                    val next = candidates[i + 1]
                    logWarn(
                        "Port $candidate in use, trying fallback " +
                            if (next == 0) "ephemeral" else next.toString(),
                    )
                }
            }
        }
        throw lastError ?: IOException("No available loopback port for System Gateway")
    }

    private fun publishGatewayState(boundPort: Int) {
        try {
            val baseDir = filesDir ?: context?.filesDir
            if (baseDir != null) {
                val logsDir = File(baseDir, "logs")
                if (!logsDir.exists()) {
                    logsDir.mkdirs()
                }
                // Write the 0600 gateway token atomically before publishing the port file.
                val tokenFile = File(logsDir, "gateway.token")
                writeSecretFileAtomic(tokenFile, "$gatewayToken\n")
                // Fail-closed: the request gate only trusts the token that is actually readable
                // from the 0600 file. If it cannot be read back, every gated route is rejected.
                publishedGatewayToken = readPublishedToken(baseDir)
                if (publishedGatewayToken == null) {
                    logWarn("gateway.token is unreadable; every authenticated gateway route will be rejected")
                }
                val pFile = File(logsDir, "gateway.port")
                AtomicFileWriter.writeTextIfChanged(pFile, "$boundPort\n")
            }
        } catch (t: Throwable) {
            logWarn("Failed to publish gateway state files: ${t.message}")
        }
    }

    @Synchronized
    fun start() {
        if (running) return
        running = true
        ready = false
        val requestedPort = this.port
        val readyLatch = CountDownLatch(1)

        val thread = Thread(
            {
                val boundSocket: ServerSocket
                try {
                    boundSocket = bindLoopbackSocket(requestedPort)
                    serverSocket = boundSocket
                    if (!running) {
                        try {
                            boundSocket.close()
                        } catch (_: Exception) {
                        }
                        return@Thread
                    }
                    val boundPort = boundSocket.localPort
                    port = boundPort
                    logInfo("System Gateway listening on http://127.0.0.1:$boundPort/gateway")
                    publishGatewayState(boundPort)
                    ready = true
                } catch (e: Exception) {
                    running = false
                    ready = false
                    logWarn("Gateway server bind failed on port $requestedPort: ${e.message}")
                    executor.shutdownNow()
                    tunnelPumpExecutor.shutdownNow()
                    return@Thread
                } finally {
                    readyLatch.countDown()
                }

                try {
                    while (running && !boundSocket.isClosed) {
                        try {
                            val client = boundSocket.accept()
                            if (!running) {
                                try {
                                    client.close()
                                } catch (_: Exception) {
                                }
                                break
                            }
                            client.soTimeout = 3000
                            activeSockets.add(client)
                            try {
                                executor.submit { handleClient(client) }
                            } catch (_: RejectedExecutionException) {
                                activeSockets.remove(client)
                                logWarn("Gateway worker pool saturated; rejecting connection")
                                try {
                                    writeJsonHttpResponse(
                                        client.getOutputStream(),
                                        503,
                                        "Service Unavailable",
                                        """{"ok":false,"error":"Gateway busy"}""",
                                    )
                                } catch (_: Exception) {
                                } finally {
                                    try {
                                        client.close()
                                    } catch (_: Exception) {
                                    }
                                }
                            }
                        } catch (_: Exception) {
                            if (!running) break
                        }
                    }
                } finally {
                    try {
                        boundSocket.close()
                    } catch (_: Exception) {
                    }
                }
            },
            "AgyGatewayServer",
        )
        thread.isDaemon = true
        acceptThread = thread
        try {
            thread.start()
        } catch (e: Throwable) {
            running = false
            ready = false
            acceptThread = null
            executor.shutdownNow()
            tunnelPumpExecutor.shutdownNow()
            throw e
        }

        try {
            if (!readyLatch.await(START_READY_TIMEOUT_MS, TimeUnit.MILLISECONDS)) {
                logWarn(
                    "Timed out waiting ${START_READY_TIMEOUT_MS}ms for System Gateway bind and state publish",
                )
            }
        } catch (_: InterruptedException) {
            Thread.currentThread().interrupt()
        }
    }

    @Synchronized
    fun stop() {
        running = false
        ready = false
        val sock = serverSocket
        serverSocket = null
        if (sock != null) {
            try {
                sock.close()
            } catch (_: Exception) {
            }
        }
        acceptThread?.interrupt()
        // Close active client/tunnel sockets so blocked SocketInputStream.read() calls unblock immediately.
        for (client in ArrayList(activeSockets)) {
            try {
                client.close()
            } catch (_: Exception) {
            }
        }
        activeSockets.clear()
        dispatcher?.releaseResources()
        executor.shutdownNow()
        tunnelPumpExecutor.shutdownNow()
        logInfo("System Gateway stopped.")
    }

    private fun handleClient(client: Socket) {
        try {
            client.use { sock ->
                wrapClientInput(sock.getInputStream()).use { input ->
                    sock.getOutputStream().use { out ->
                        try {
                            handleClientStreams(sock, input, out)
                        } catch (br: BadRequestException) {
                            logDebug("Gateway bad request: ${br.message}")
                            writeJsonHttpResponse(
                                out,
                                400,
                                "Bad Request",
                                JSONObject().put("ok", false).put("error", br.message ?: "bad request").toString(),
                            )
                        } catch (ptl: PayloadTooLargeException) {
                            logWarn("Gateway request payload too large: ${ptl.message}")
                            writeJsonHttpResponse(
                                out,
                                413,
                                "Payload Too Large",
                                """{"ok":false,"error":"payload too large"}""",
                            )
                        } catch (err: OutOfMemoryError) {
                            handleCriticalClientError(out, err)
                        } catch (err: StackOverflowError) {
                            handleCriticalClientError(out, err)
                        }
                    }
                }
            }
        } catch (e: Exception) {
            logDebug("client error: ${e.message}")
        } catch (err: OutOfMemoryError) {
            logWarn("Gateway client stream error (${err.javaClass.simpleName}): ${err.message}")
        } catch (err: StackOverflowError) {
            logWarn("Gateway client stream error (${err.javaClass.simpleName}): ${err.message}")
        } finally {
            activeSockets.remove(client)
        }
    }

    private fun handleCriticalClientError(out: OutputStream, err: Error) {
        val name = err.javaClass.simpleName
        logWarn("Gateway critical error ($name): ${err.message}")
        try {
            writeJsonHttpResponse(
                out,
                503,
                "Service Unavailable",
                """{"ok":false,"error":"Gateway resource limit exceeded: $name"}""",
            )
        } catch (_: Throwable) {
        }
    }

    @Throws(Exception::class)
    private fun handleClientStreams(sock: Socket, input: BufferedInputStream, out: OutputStream) {
        // Read HTTP headers line by line from the single buffered stream
        val reqLine = readHeaderLine(input) ?: return

        val parts = reqLine.split(' ')
        if (parts.size < 2) return
        val method = parts[0].uppercase(Locale.US)
        val path = parts[1]

        var contentLength = 0
        var sawContentLength = false
        var isChunked = false
        var hasNonEmptyOrigin = false
        var providedGatewayToken: String? = null
        var providedBearerToken: String? = null
        var providedApiKeyToken: String? = null
        var providedProxyToken: String? = null
        val headersMap = LinkedHashMap<String, String>()
        var headerCount = 0
        while (true) {
            val line = readHeaderLine(input)
            if (line == null || line.isEmpty()) break
            headerCount++
            if (headerCount > MAX_HEADER_COUNT) {
                throw BadRequestException("too many headers")
            }
            val colonIdx = line.indexOf(':')
            if (colonIdx <= 0) {
                throw BadRequestException("malformed header")
            }
            val rawName = line.substring(0, colonIdx)
            val hName = rawName.trim()
            val hVal = line.substring(colonIdx + 1).trim()
            headersMap[hName] = hVal
            if ("origin".equals(hName, ignoreCase = true) && hVal.isNotEmpty()) {
                hasNonEmptyOrigin = true
            } else if (HEADER_GATEWAY_TOKEN.equals(hName, ignoreCase = true)) {
                providedGatewayToken = hVal
            } else if (HEADER_AUTHORIZATION.equals(hName, ignoreCase = true)) {
                // Core-side clients pass the same token as a Bearer credential.
                if (hVal.regionMatches(0, BEARER_PREFIX, 0, BEARER_PREFIX.length, ignoreCase = true)) {
                    providedBearerToken = hVal.substring(BEARER_PREFIX.length).trim()
                }
            } else if (HEADER_GOOG_API_KEY.equals(hName, ignoreCase = true)) {
                // Native GenAI wire protocol sends the gateway key here.
                providedApiKeyToken = hVal
            } else if ("proxy-authorization".equals(hName, ignoreCase = true)) {
                providedProxyToken = extractProxyAuthorizationToken(hVal)
            } else if ("content-length".equals(hName, ignoreCase = true)) {
                if (rawName != hName) {
                    throw BadRequestException("whitespace in Content-Length header name")
                }
                val parsedLen = try {
                    hVal.toLong()
                } catch (_: NumberFormatException) {
                    throw BadRequestException("invalid Content-Length")
                }
                if (parsedLen < 0L) {
                    throw BadRequestException("invalid Content-Length")
                }
                if (parsedLen > MAX_BODY_BYTES.toLong()) {
                    throw PayloadTooLargeException("Payload too large: $parsedLen")
                }
                if (sawContentLength && contentLength != parsedLen.toInt()) {
                    throw BadRequestException("conflicting Content-Length headers")
                }
                sawContentLength = true
                contentLength = parsedLen.toInt()
            } else if ("transfer-encoding".equals(hName, ignoreCase = true)) {
                if (rawName != hName) {
                    throw BadRequestException("whitespace in Transfer-Encoding header name")
                }
                if (hVal.lowercase(Locale.US).contains("chunked")) {
                    isChunked = true
                }
            }
        }

        if (sawContentLength && isChunked) {
            throw BadRequestException("ambiguous Content-Length and Transfer-Encoding")
        }
        if (contentLength < 0) {
            throw BadRequestException("invalid Content-Length")
        }
        if (contentLength > MAX_BODY_BYTES) {
            throw PayloadTooLargeException("Payload too large: $contentLength")
        }

        // Reject ANY request carrying a non-empty browser Origin header to block drive-by CSRF.
        if (hasNonEmptyOrigin || hasNonEmptyOriginHeader(headersMap)) {
            writeJsonHttpResponse(out, 403, "Forbidden", """{"ok":false,"error":"forbidden origin"}""")
            return
        }

        if ("CONNECT" == method) {
            if (!isAuthorizedGatewayRequest(providedGatewayToken, providedBearerToken, providedApiKeyToken) &&
                !matchesGatewayToken(publishedGatewayToken, providedProxyToken)
            ) {
                writeJsonHttpResponse(out, 401, "Unauthorized", """{"ok":false,"error":"unauthorized"}""")
                return
            }
            if (!connectTunnelSlots.tryAcquire()) {
                writeJsonHttpResponse(out, 503, "Service Unavailable", """{"ok":false,"error":"too many active tunnels"}""")
                return
            }
            try {
                LoopbackHttpProxy.handleConnect(
                    path,
                    headersMap,
                    sock,
                    input,
                    out,
                    port,
                    tunnelPumpExecutor,
                    TUNNEL_ACTIVITY_CALLBACK,
                )
            } finally {
                connectTunnelSlots.release()
            }
            return
        }

        if (path.regionMatches(0, "http://", 0, 7, ignoreCase = true)) {
            if (!isAuthorizedGatewayRequest(providedGatewayToken, providedBearerToken, providedApiKeyToken) &&
                !matchesGatewayToken(publishedGatewayToken, providedProxyToken)
            ) {
                writeJsonHttpResponse(out, 401, "Unauthorized", """{"ok":false,"error":"unauthorized"}""")
                return
            }
            sock.soTimeout = 30_000
            val bodyBytes = readRequestBodyBytes(input, contentLength, isChunked)
            CoreServerService.acquireWakeLease(
                WakeLockHolder.LEASE_GATEWAY_REQUEST,
                WakeLockHolder.GATEWAY_REQUEST_LEASE_TIMEOUT_MS,
            )
            try {
                LoopbackHttpProxy.handleHttpForward(method, path, headersMap, bodyBytes, out, port)
            } finally {
                CoreServerService.releaseWakeLease(WakeLockHolder.LEASE_GATEWAY_REQUEST)
            }
            return
        }

        // Authenticate BEFORE any route dispatch so model discovery and inference cannot be
        // reached without the 0600 gateway token. CONNECT and absolute-URI proxying
        // are authenticated above with the same token.
        if (isGatewayAuthRequiredPath(path) &&
            !isAuthorizedGatewayRequest(providedGatewayToken, providedBearerToken, providedApiKeyToken)
        ) {
            writeJsonHttpResponse(out, 401, "Unauthorized", """{"ok":false,"error":"unauthorized"}""")
            return
        }

        if ("/cloudcode" == path || path.startsWith("/cloudcode/")) {
            val expectedToken = publishedGatewayToken
            if (expectedToken.isNullOrEmpty()) {
                writeJsonHttpResponse(out, 401, "Unauthorized", """{"ok":false,"error":"unauthorized"}""")
                return
            }
            var effectivePath = path
            val expectedPathTok = deriveCloudCodePathToken(expectedToken)
            val stripped = stripAndValidateCloudCodePath(path, expectedPathTok)
            if (stripped != null) {
                effectivePath = stripped
            } else if (!isAuthorizedGatewayRequest(providedGatewayToken, providedBearerToken, providedApiKeyToken)) {
                writeJsonHttpResponse(out, 401, "Unauthorized", """{"ok":false,"error":"unauthorized"}""")
                return
            }
            sock.soTimeout = 180_000
            val bodyBytes = readRequestBodyBytes(input, contentLength, isChunked)
            val ctx = context
            if (ctx == null) {
                writeJsonHttpResponse(out, 503, "Service Unavailable", """{"ok":false,"error":"context unavailable"}""")
                return
            }
            CoreServerService.acquireWakeLease(
                WakeLockHolder.LEASE_AI_STREAM,
                WakeLockHolder.STREAM_LEASE_TIMEOUT_MS,
            )
            try {
                CloudCodeHybridProxy.handle(ctx, method, effectivePath, headersMap, bodyBytes, sock, out)
            } finally {
                CoreServerService.releaseWakeLease(WakeLockHolder.LEASE_AI_STREAM)
            }
            return
        }

        if ("GET" == method && (path.startsWith("/v1/models") || path.startsWith("/models"))) {
            val ctx = context
            val bodyStr = if (ctx != null) {
                AiModelManager.buildLocalModelsListJson(ctx)
            } else {
                """{"object":"list","data":[]}"""
            }
            writeJsonHttpResponse(out, 200, "OK", bodyStr)
            return
        }

        if ("GET" == method && path.startsWith("/v1beta/models")) {
            val ctx = context
            val bodyStr = if (ctx != null) {
                AiModelManager.buildLocalGenAiModelsListJson(ctx)
            } else {
                """{"models":[]}"""
            }
            writeJsonHttpResponse(out, 200, "OK", bodyStr)
            return
        }

        if ("POST" == method && (
                path.startsWith("/v1/chat/completions") ||
                    path.startsWith("/chat/completions") ||
                    path.startsWith("/v1/messages") ||
                    path.startsWith("/messages") ||
                    path.startsWith("/v1beta/")
                )
        ) {
            sock.soTimeout = 180_000
            val bodyStr = readRequestBody(input, contentLength, isChunked)
            val ctx = context
            if (ctx == null) {
                writeJsonHttpResponse(out, 503, "Service Unavailable", """{"ok":false,"error":"context unavailable"}""")
                return
            }
            try {
                sock.soTimeout = 0
                sock.keepAlive = true
            } catch (_: Exception) {
            }
            CoreServerService.acquireWakeLease(
                WakeLockHolder.LEASE_AI_STREAM,
                WakeLockHolder.STREAM_LEASE_TIMEOUT_MS,
            )
            try {
                if (path.startsWith("/v1beta/")) {
                    AiModelManager.proxyNativeGenAi(ctx, path, bodyStr, out)
                } else if (path.startsWith("/v1/messages") || path.startsWith("/messages")) {
                    AiModelManager.proxyNativeAnthropicMessages(ctx, bodyStr, out)
                } else {
                    AiModelManager.proxyChatCompletions(ctx, bodyStr, out)
                }
            } finally {
                CoreServerService.releaseWakeLease(WakeLockHolder.LEASE_AI_STREAM)
            }
            return
        }

        if (path.startsWith("/gateway/status")) {
            writeJsonHttpResponse(
                out,
                200,
                "OK",
                """{"ok":true,"status":"online","port":$port}""",
            )
            return
        }

        var responseJson = JSONObject()
        if (path.startsWith("/gateway/logs")) {
            responseJson.put("ok", true)
            responseJson.put(
                "logs",
                if (logBuffer != null) LogRingBuffer.toJsonArray(logBuffer.getRecent(50)) else JSONArray(),
            )
        } else if (path.startsWith("/gateway/commands")) {
            responseJson.put("ok", true)
            responseJson.put(
                "commands",
                if (dispatcher != null) {
                    CommandHistory.toJsonArray(dispatcher.getCommandHistory().getRecent(20))
                } else {
                    JSONArray()
                },
            )
        } else if (path.startsWith("/gateway/crash")) {
            val crash = CrashRecorder.getLatestCrash()
            responseJson.put("ok", true)
            responseJson.put("crash", crash ?: JSONObject.NULL)
        } else if ("POST" == method && path.startsWith("/gateway")) {
            val bodyStr = readRequestBody(input, contentLength, isChunked)
            val req = if (bodyStr.isNotEmpty()) {
                try {
                    JSONObject(bodyStr)
                } catch (_: JSONException) {
                    throw BadRequestException("invalid JSON body")
                }
            } else {
                JSONObject()
            }
            val cmd = req.optString("command", "")
            val payload = req.optJSONObject("payload")
            if (dispatcher != null) {
                responseJson = dispatcher.dispatch(cmd, payload)
            } else {
                responseJson.put("ok", false)
                responseJson.put("error", "dispatcher unavailable")
            }
        } else {
            responseJson.put("ok", false)
            responseJson.put("error", "not found")
        }

        val httpStatus = responseJson.optInt("status", 200)
        if (httpStatus in 400..599) {
            writeJsonHttpResponse(out, httpStatus, httpReasonPhrase(httpStatus), responseJson.toString())
        } else {
            writeJsonHttpResponse(out, 200, "OK", responseJson.toString())
        }
    }

    /**
     * Fail-closed request authorization: the expected token is the one actually readable from
     * `logs/gateway.token`. While that file is unreadable nothing is authorized.
     */
    fun isAuthorizedGatewayRequest(
        headerToken: String?,
        bearerToken: String?,
        apiKeyToken: String?,
    ): Boolean {
        val expected = publishedGatewayToken
        if (expected == null || expected.isEmpty()) {
            return false
        }
        return matchesGatewayToken(expected, headerToken) ||
            matchesGatewayToken(expected, bearerToken) ||
            matchesGatewayToken(expected, apiKeyToken)
    }

    /**
     * Bounded queue that prefers scaling worker threads up to [EXECUTOR_MAX_POOL_SIZE]
     * before buffering waiting connections. Prevents 4 long-lived `CONNECT` tunnels from
     * starving subsequent HTTPS/OAuth requests inside a 64-slot FIFO queue.
     */
    private class ScalingQueue(capacity: Int) : LinkedBlockingQueue<Runnable>(capacity) {
        @Volatile
        private var owner: ThreadPoolExecutor? = null

        fun setOwner(owner: ThreadPoolExecutor) {
            this.owner = owner
        }

        override fun offer(e: Runnable): Boolean {
            val exec = owner
            if (exec != null && exec.poolSize < exec.maximumPoolSize) {
                return false
            }
            return super.offer(e)
        }

        fun forceOffer(r: Runnable): Boolean = super.offer(r)
    }

    /**
     * [ByteArrayOutputStream] exposing its backing buffer directly to eliminate redundant
     * 2x peak body copies on exact-sized or single-read payloads.
     */
    private class DirectByteArrayOutputStream(initialCapacity: Int = 256) :
        ByteArrayOutputStream(initialCapacity) {

        fun rawBuffer(): ByteArray = buf

        fun toExactByteArray(): ByteArray {
            if (count == 0) return EMPTY_BYTES
            return if (count == buf.size) buf else Arrays.copyOf(buf, count)
        }
    }

    internal class PayloadTooLargeException(message: String) : IOException(message)
    internal class BadRequestException(message: String) : IOException(message)

    companion object {
        private const val TAG = "SystemGateway"
        const val DEFAULT_PORT = 45260
        const val FALLBACK_PORT_PRIMARY = 45266
        const val FALLBACK_PORT_SECONDARY = 45268

        // Reserved by RemoteRelayServer (PRIMARY_PORT=45262, FALLBACK_PORT=45264).
        private const val RESERVED_REMOTE_RELAY_PRIMARY = 45262
        private const val RESERVED_REMOTE_RELAY_FALLBACK = 45264
        private const val START_READY_TIMEOUT_MS = 2000L
        const val CLIENT_INPUT_BUFFER_BYTES = 8192
        const val HEADER_GATEWAY_TOKEN = "X-Agy-Gateway-Token"
        const val HEADER_AUTHORIZATION = "Authorization"
        const val HEADER_GOOG_API_KEY = "x-goog-api-key"
        private const val BEARER_PREFIX = "Bearer "
        private const val MAX_TOKEN_FILE_BYTES = 4096

        private const val EXECUTOR_CORE_POOL_SIZE = 4
        private const val EXECUTOR_MAX_POOL_SIZE = 32
        private const val MAX_CONCURRENT_CONNECT_TUNNELS = 16
        private const val EXECUTOR_QUEUE_CAPACITY = 64
        private const val EXECUTOR_KEEP_ALIVE_SEC = 60L

        private const val MAX_HEADER_LINE_BYTES = 8192
        private const val MAX_HEADER_COUNT = 256
        const val MAX_BODY_BYTES = 64 * 1024 * 1024
        private const val CHUNK_READ_BUFFER_BYTES = 16 * 1024
        private const val MAX_INITIAL_CHUNK_CAPACITY = 1024 * 1024

        private val EMPTY_BYTES = ByteArray(0)
        private val SECURE_RANDOM = SecureRandom()
        private val HEX_CHARS = "0123456789abcdef".toCharArray()

        private val TUNNEL_ACTIVITY_CALLBACK = Runnable {
            CoreServerService.pulseWakeLease(
                WakeLockHolder.LEASE_TUNNEL_ACTIVITY,
                WakeLockHolder.TUNNEL_ACTIVITY_LEASE_TIMEOUT_MS,
            )
        }

        @JvmStatic
        fun createBoundedExecutor(): ThreadPoolExecutor {
            val queue = ScalingQueue(EXECUTOR_QUEUE_CAPACITY)
            val pool = ThreadPoolExecutor(
                EXECUTOR_CORE_POOL_SIZE,
                EXECUTOR_MAX_POOL_SIZE,
                EXECUTOR_KEEP_ALIVE_SEC,
                TimeUnit.SECONDS,
                queue,
                ThreadFactory { r ->
                    Thread(r, "AgyGatewayWorker").apply { isDaemon = true }
                },
                RejectedExecutionHandler { r, exec ->
                    if (exec.isShutdown || !queue.forceOffer(r)) {
                        throw RejectedExecutionException("Gateway worker pool saturated")
                    }
                },
            )
            queue.setOwner(pool)
            pool.allowCoreThreadTimeOut(true)
            return pool
        }

        /**
         * Dedicated bounded pool for `CONNECT` client-to-upstream pumps so tunnel relay
         * threads never contend with or deadlock against accept workers.
         */
        @JvmStatic
        fun createTunnelPumpExecutor(): ThreadPoolExecutor {
            return ThreadPoolExecutor(
                0,
                EXECUTOR_MAX_POOL_SIZE * 2,
                EXECUTOR_KEEP_ALIVE_SEC,
                TimeUnit.SECONDS,
                SynchronousQueue(),
                ThreadFactory { r ->
                    Thread(r, "AgyGatewayTunnelPump").apply { isDaemon = true }
                },
                ThreadPoolExecutor.AbortPolicy(),
            )
        }

        @JvmStatic
        fun isReservedPort(candidate: Int): Boolean {
            return candidate == RESERVED_REMOTE_RELAY_PRIMARY ||
                candidate == RESERVED_REMOTE_RELAY_FALLBACK
        }

        /**
         * Builds the ordered list of loopback port candidates for the gateway.
         * Avoids RemoteRelayServer's reserved ports (45262/45264) and terminates
         * with ephemeral port 0 so startup never collides or fails on port contention.
         */
        @JvmStatic
        fun buildBindPortCandidates(preferredPort: Int): IntArray {
            if (preferredPort <= 0) {
                return intArrayOf(0)
            }
            val raw = intArrayOf(
                preferredPort,
                FALLBACK_PORT_PRIMARY,
                FALLBACK_PORT_SECONDARY,
                0,
            )
            val unique = IntArray(raw.size)
            var count = 0
            for (candidate in raw) {
                if (isReservedPort(candidate)) {
                    continue
                }
                var duplicate = false
                for (i in 0 until count) {
                    if (unique[i] == candidate) {
                        duplicate = true
                        break
                    }
                }
                if (!duplicate) {
                    unique[count++] = candidate
                }
            }
            return Arrays.copyOf(unique, count)
        }

        /**
         * Reads back the token written to `logs/gateway.token`, so request authentication is
         * anchored on the same 0600 file the CLI bridge reads. Returns `null` when the file is
         * missing, empty or unreadable; callers must treat that as "deny" (fail-closed).
         */
        private fun readPublishedToken(baseDir: File?): String? {
            if (baseDir == null) {
                return null
            }
            val tokenFile = File(File(baseDir, "logs"), "gateway.token")
            if (!tokenFile.isFile) {
                return null
            }
            return try {
                FileInputStream(tokenFile).use { input ->
                    val baos = DirectByteArrayOutputStream(128)
                    val buf = ByteArray(128)
                    while (true) {
                        val n = input.read(buf)
                        if (n == -1) break
                        baos.write(buf, 0, n)
                        if (baos.size() > MAX_TOKEN_FILE_BYTES) {
                            return null
                        }
                    }
                    val token = String(baos.rawBuffer(), 0, baos.size(), StandardCharsets.UTF_8).trim()
                    token.ifEmpty { null }
                }
            } catch (_: Throwable) {
                null
            }
        }

        @JvmStatic
        fun wrapClientInput(raw: InputStream): BufferedInputStream {
            if (raw is BufferedInputStream) {
                return raw
            }
            return BufferedInputStream(raw, CLIENT_INPUT_BUFFER_BYTES)
        }

        @Throws(IOException::class)
        private fun readRequestBody(input: InputStream, contentLength: Int, isChunked: Boolean): String {
            return String(readRequestBodyBytes(input, contentLength, isChunked), StandardCharsets.UTF_8)
        }

        @JvmStatic
        @Throws(IOException::class)
        fun readRequestBodyBytes(input: InputStream, contentLength: Int, isChunked: Boolean): ByteArray {
            if (isChunked) {
                var baos: DirectByteArrayOutputStream? = null
                var chunkBuf: ByteArray? = null
                var emptyLines = 0
                while (true) {
                    var sizeLine = readHeaderLine(input)
                        ?: throw IOException("Unexpected EOF in chunked body")
                    val semi = sizeLine.indexOf(';')
                    if (semi >= 0) {
                        sizeLine = sizeLine.substring(0, semi)
                    }
                    sizeLine = sizeLine.trim()
                    if (sizeLine.isEmpty()) {
                        if (++emptyLines > 8) {
                            throw IOException("Too many blank lines in chunked body")
                        }
                        continue
                    }
                    emptyLines = 0
                    val chunkSize = try {
                        sizeLine.toInt(16)
                    } catch (e: NumberFormatException) {
                        throw IOException("Invalid chunk size: $sizeLine", e)
                    }
                    val currentSize = baos?.size() ?: 0
                    if (chunkSize < 0) {
                        throw IOException("Chunked payload invalid: $chunkSize")
                    }
                    if (chunkSize > MAX_BODY_BYTES - currentSize) {
                        throw PayloadTooLargeException("Chunked payload too large")
                    }
                    if (chunkSize == 0) {
                        // Drain optional trailing headers until empty line (bounded)
                        var trailers = 0
                        while (true) {
                            val trailer = readHeaderLine(input)
                            if (trailer == null || trailer.isEmpty()) break
                            if (++trailers > 64) {
                                throw IOException("Too many chunked trailers")
                            }
                        }
                        break
                    }
                    val out = baos ?: DirectByteArrayOutputStream(minOf(chunkSize, MAX_INITIAL_CHUNK_CAPACITY)).also {
                        baos = it
                    }
                    val buf = chunkBuf ?: ByteArray(CHUNK_READ_BUFFER_BYTES).also {
                        chunkBuf = it
                    }
                    var remaining = chunkSize
                    while (remaining > 0) {
                        val r = input.read(buf, 0, minOf(remaining, buf.size))
                        if (r == -1) {
                            throw IOException("Unexpected EOF in chunked body")
                        }
                        out.write(buf, 0, r)
                        remaining -= r
                    }
                    // Read trailing CRLF after chunk data
                    readHeaderLine(input)
                }
                return baos?.toExactByteArray() ?: EMPTY_BYTES
            }
            if (contentLength <= 0) {
                return EMPTY_BYTES
            }
            if (contentLength > MAX_BODY_BYTES) {
                throw PayloadTooLargeException("Payload too large: $contentLength")
            }
            val payloadBytes = ByteArray(contentLength)
            var read = 0
            while (read < contentLength) {
                val r = input.read(payloadBytes, read, contentLength - read)
                if (r == -1) break
                read += r
            }
            if (read < contentLength) {
                throw IOException("Unexpected EOF while reading LLM body: expected $contentLength, got $read")
            }
            return payloadBytes
        }

        /**
         * True for every route that requires [HEADER_GATEWAY_TOKEN]: all gateway routes plus the
         * inference/model-discovery surfaces (`/v1/...`, `/v1beta/...` and their bare aliases).
         * CONNECT and absolute-URI `http://` proxying use the same token check.
         */
        @JvmStatic
        fun isGatewayAuthRequiredPath(path: String?): Boolean {
            if (path == null) {
                return false
            }
            val query = path.indexOf('?')
            val p = if (query >= 0) path.substring(0, query) else path
            return p.startsWith("/gateway") ||
                p == "/v1" || p.startsWith("/v1/") ||
                p == "/v1beta" || p.startsWith("/v1beta/") ||
                p.startsWith("/models") ||
                p.startsWith("/chat/completions") ||
                p.startsWith("/messages")
        }

        /**
         * Decodes a Basic Proxy-Authorization payload. Android uses platform Base64;
         * host JVM unit tests fall back when the Android stub returns no bytes.
         */
        private fun decodeProxyBasicPayload(payload: String): ByteArray? {
            try {
                val decoded = Base64.decode(payload, Base64.DEFAULT)
                if (decoded != null && decoded.isNotEmpty()) return decoded
            } catch (_: Throwable) {
            }
            return try {
                java.util.Base64.getDecoder().decode(payload)
            } catch (_: Throwable) {
                null
            }
        }

        /** Extracts the gateway token from Proxy-Authorization (Basic user:token, Bearer, or raw). */
        @JvmStatic
        fun extractProxyAuthorizationToken(rawHeader: String?): String? {
            val raw = rawHeader?.trim().orEmpty()
            if (raw.isEmpty()) return null
            if (raw.regionMatches(0, BEARER_PREFIX, 0, BEARER_PREFIX.length, ignoreCase = true)) {
                return raw.substring(BEARER_PREFIX.length).trim().ifEmpty { null }
            }
            if (raw.regionMatches(0, "Basic ", 0, 6, ignoreCase = true)) {
                return try {
                    val decodedBytes = decodeProxyBasicPayload(raw.substring(6).trim()) ?: return null
                    val decoded = String(decodedBytes, StandardCharsets.UTF_8)
                    val colon = decoded.indexOf(':')
                    if (colon >= 0) {
                        val pass = decoded.substring(colon + 1)
                        if (pass.isNotEmpty()) pass else decoded.substring(0, colon).ifEmpty { null }
                    } else {
                        decoded.ifEmpty { null }
                    }
                } catch (_: Throwable) {
                    null
                }
            }
            return raw
        }

        /** Builds an HTTP proxy URL that carries the gateway token as Basic credentials. */
        @JvmStatic
        fun buildAuthenticatedProxyUrl(gatewayPort: Int, gatewayToken: String?): String {
            val token = gatewayToken?.trim().orEmpty()
            return if (token.isEmpty()) {
                "http://127.0.0.1:$gatewayPort"
            } else {
                "http://agy:$token@127.0.0.1:$gatewayPort"
            }
        }

        /** Constant-time comparison of a presented token against the expected one. */
        @JvmStatic
        fun matchesGatewayToken(expected: String?, provided: String?): Boolean {
            if (expected == null || provided == null) {
                return false
            }
            return MessageDigest.isEqual(
                expected.toByteArray(StandardCharsets.UTF_8),
                provided.toByteArray(StandardCharsets.UTF_8),
            )
        }

        /**
         * Derives a per-boot 128-bit URL path segment token (`k<32-hex>`) from the 256-bit
         * gateway token via domain-separated SHA-256 so `language_server` can authenticate
         * `/cloudcode` requests without exposing the raw gateway token in argv or URLs.
         */
        @JvmStatic
        fun deriveCloudCodePathToken(gatewayToken: String?): String {
            val trimmed = gatewayToken?.trim().orEmpty()
            if (trimmed.isEmpty()) return ""
            val digest = MessageDigest.getInstance("SHA-256")
                .digest(("cloudcode:$trimmed").toByteArray(StandardCharsets.UTF_8))
            val sb = StringBuilder(33)
            sb.append('k')
            for (i in 0 until 16) {
                val v = digest[i].toInt() and 0xff
                sb.append(HEX_CHARS[v ushr 4])
                sb.append(HEX_CHARS[v and 0x0f])
            }
            return sb.toString()
        }

        @JvmOverloads
        @JvmStatic
        fun buildCloudCodeEndpointUrl(gwPort: Int, gatewayToken: String?, epoch: Number? = null): String {
            val pathToken = deriveCloudCodePathToken(gatewayToken)
            val epochVal = epoch?.toLong() ?: 0L
            return when {
                pathToken.isNotEmpty() && epochVal > 0L ->
                    "http://127.0.0.1:$gwPort/cloudcode/$pathToken/s$epochVal"
                pathToken.isNotEmpty() ->
                    "http://127.0.0.1:$gwPort/cloudcode/$pathToken"
                epochVal > 0L ->
                    "http://127.0.0.1:$gwPort/cloudcode/s$epochVal"
                else ->
                    "http://127.0.0.1:$gwPort/cloudcode"
            }
        }

        @JvmStatic
        fun stripAndValidateCloudCodePath(rawPath: String, expectedPathToken: String): String? {
            if (expectedPathToken.isEmpty()) return null
            val qIdx = rawPath.indexOf('?')
            val pathPart = if (qIdx >= 0) rawPath.substring(0, qIdx) else rawPath
            val queryPart = if (qIdx >= 0) rawPath.substring(qIdx) else ""
            val prefix = "/cloudcode/"
            if (!pathPart.startsWith(prefix)) return null
            val rest = pathPart.substring(prefix.length)
            val slash = rest.indexOf('/')
            val seg = if (slash >= 0) rest.substring(0, slash) else rest
            val remainder = if (slash >= 0) rest.substring(slash) else ""
            if (!matchesGatewayToken(expectedPathToken, seg)) return null
            return "/cloudcode$remainder$queryPart"
        }

        @JvmStatic
        fun hasNonEmptyOriginHeader(headers: Map<String, String>?): Boolean {
            if (headers == null || headers.isEmpty()) {
                return false
            }
            for ((k, v) in headers) {
                if ("origin".equals(k.trim(), ignoreCase = true) && v.trim().isNotEmpty()) {
                    return true
                }
            }
            return false
        }

        private fun httpReasonPhrase(code: Int): String = when (code) {
            400 -> "Bad Request"
            401 -> "Unauthorized"
            403 -> "Forbidden"
            404 -> "Not Found"
            405 -> "Method Not Allowed"
            409 -> "Conflict"
            413 -> "Payload Too Large"
            429 -> "Too Many Requests"
            500 -> "Internal Server Error"
            502 -> "Bad Gateway"
            503 -> "Service Unavailable"
            504 -> "Gateway Timeout"
            else -> "Error"
        }

        @JvmStatic
        fun generateHexToken(byteCount: Int): String {
            val bytes = ByteArray(byteCount)
            SECURE_RANDOM.nextBytes(bytes)
            val out = CharArray(byteCount * 2)
            for (i in bytes.indices) {
                val v = bytes[i].toInt() and 0xFF
                out[i * 2] = HEX_CHARS[v ushr 4]
                out[i * 2 + 1] = HEX_CHARS[v and 0x0F]
            }
            return String(out)
        }

        @JvmStatic
        fun writeSecretFileAtomic(target: File, content: String) {
            val dir = target.parentFile
            if (dir != null && !dir.exists() && !dir.mkdirs()) {
                return
            }
            val tmp = File(dir, "${target.name}.tmp")
            try {
                if (tmp.exists()) {
                    tmp.delete()
                }
                if (tmp.createNewFile()) {
                    applyPrivateMode(tmp)
                }
                FileOutputStream(tmp).use { out ->
                    applyPrivateMode(tmp)
                    out.write(content.toByteArray(StandardCharsets.UTF_8))
                    out.flush()
                    out.fd.sync()
                }
                if (!tmp.renameTo(target)) {
                    if (!(target.delete() && tmp.renameTo(target))) {
                        tmp.delete()
                        return
                    }
                }
                applyPrivateMode(target)
            } catch (_: Throwable) {
                try {
                    tmp.delete()
                } catch (_: Throwable) {
                }
            }
        }

        @JvmStatic
        fun applyPrivateMode(f: File?) {
            if (f == null || !f.exists()) {
                return
            }
            try {
                Os.chmod(f.absolutePath, 0x180) // 0600 (rw-------)
            } catch (_: Throwable) {
            }
            try {
                f.setReadable(false, false)
                f.setReadable(true, true)
                f.setWritable(false, false)
                f.setWritable(true, true)
            } catch (_: Throwable) {
            }
        }

        @Throws(IOException::class)
        private fun writeJsonHttpResponse(out: OutputStream, code: Int, reason: String, jsonBody: String) {
            val bytes = jsonBody.toByteArray(StandardCharsets.UTF_8)
            val header = "HTTP/1.1 $code $reason\r\n" +
                "Content-Type: application/json; charset=utf-8\r\n" +
                "Content-Length: ${bytes.size}\r\n" +
                "Connection: close\r\n\r\n"
            out.write(header.toByteArray(StandardCharsets.UTF_8))
            out.write(bytes)
            out.flush()
        }

        private fun logInfo(msg: String) {
            try {
                Log.i(TAG, msg)
            } catch (_: Throwable) {
            }
        }

        private fun logWarn(msg: String) {
            try {
                Log.w(TAG, msg)
            } catch (_: Throwable) {
            }
        }

        private fun logDebug(msg: String) {
            try {
                Log.d(TAG, msg)
            } catch (_: Throwable) {
            }
        }

        @JvmStatic
        @Throws(IOException::class)
        fun readHeaderLine(input: InputStream): String? {
            val baos = DirectByteArrayOutputStream(128)
            var totalRead = 0
            var b: Int
            while (true) {
                b = input.read()
                if (b == -1) break
                if (b == '\n'.code) {
                    break
                }
                if (++totalRead > MAX_HEADER_LINE_BYTES) {
                    throw IOException("HTTP header line exceeded limit of $MAX_HEADER_LINE_BYTES bytes")
                }
                if (b == '\r'.code) {
                    continue
                }
                baos.write(b)
            }
            if (b == -1 && totalRead == 0) {
                return null
            }
            return String(baos.rawBuffer(), 0, baos.size(), StandardCharsets.UTF_8)
        }
    }
}

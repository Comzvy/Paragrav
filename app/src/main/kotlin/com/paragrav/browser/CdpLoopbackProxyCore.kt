package com.paragrav.browser

import com.paragrav.util.IoUtil
import java.io.BufferedInputStream
import java.io.ByteArrayOutputStream
import java.io.EOFException
import java.io.File
import java.io.IOException
import java.io.InputStream
import java.io.OutputStream
import java.net.InetAddress
import java.net.InetSocketAddress
import java.net.ServerSocket
import java.net.Socket
import java.nio.charset.StandardCharsets
import java.util.Collections
import java.util.Locale
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.LinkedBlockingQueue
import java.util.concurrent.RejectedExecutionException
import java.util.concurrent.ThreadPoolExecutor
import java.util.concurrent.TimeUnit

/**
 * Pure-JVM loopback CDP router.
 * Prefers an external Chrome CDP endpoint (e.g. adb-forwarded `127.0.0.1:9222`)
 * when available, otherwise lazily resolves the built-in `:browser` WebView backend.
 */
class CdpLoopbackProxyCore(
    private val filesDir: File?,
    private val cacheDir: File?,
    private val preferredPort: Int,
    private val backendResolver: BackendResolver,
) {

    data class BuiltinEndpoint(
        val port: Int,
        val adapterToken: String?,
    )

    fun interface BackendResolver {
        @Throws(IOException::class)
        fun ensureBuiltinBackendPort(): Int

        fun getBuiltinAdapterToken(): String? = null

        @Throws(IOException::class)
        fun resolveBuiltinEndpoint(): BuiltinEndpoint =
            BuiltinEndpoint(ensureBuiltinBackendPort(), getBuiltinAdapterToken())
    }

    private class BackendTarget(
        val port: Int,
        val mode: String,
        val externalBrowserWsPath: String?,
        val adapterToken: String?,
    )

    private class HttpMessageHead(
        val startLine: String,
        val headers: Map<String, String>,
        val hasNonEmptyOrigin: Boolean,
        val hostHeaderCount: Int,
        val hasInvalidDuplicateHeaders: Boolean = false,
        val hasTransferEncoding: Boolean = false,
    )

    private val activeSockets: MutableSet<Socket> = Collections.newSetFromMap(ConcurrentHashMap())

    private val browserWsSecret: String = CdpJsonUtil.generateHexToken(32)
    private val browserWsPath: String = "${CdpConfigSeeder.WS_BROWSER_PATH}/$browserWsSecret"

    private val executor: ThreadPoolExecutor = ThreadPoolExecutor(
        MAX_ROUTER_THREADS,
        MAX_ROUTER_THREADS,
        30L,
        TimeUnit.SECONDS,
        LinkedBlockingQueue(64),
        CdpJsonUtil.namedDaemonFactory("AgyCdpRouter"),
    ).apply { allowCoreThreadTimeOut(true) }

    // Separate pool for reverse WebSocket pumps so 32 active client handlers can never
    // deadlock waiting on their companion pump threads in the same bounded executor.
    private val wsPumpExecutor: ThreadPoolExecutor = ThreadPoolExecutor(
        MAX_ROUTER_THREADS,
        MAX_ROUTER_THREADS,
        30L,
        TimeUnit.SECONDS,
        LinkedBlockingQueue(64),
        CdpJsonUtil.namedDaemonFactory("AgyCdpRouterPump"),
    ).apply { allowCoreThreadTimeOut(true) }

    @Volatile
    private var running: Boolean = false

    @Volatile
    private var stopped: Boolean = false

    @Volatile
    private var actualPort: Int = -1

    @Volatile
    private var activeBackendMode: String = "idle"

    private var serverSocket: ServerSocket? = null
    private var acceptThread: Thread? = null

    fun getBrowserWsPath(): String = browserWsPath

    internal fun getBrowserWsSecret(): String = browserWsSecret

    @Synchronized
    @Throws(IOException::class)
    fun start(): Int {
        if (stopped) {
            return -1
        }
        val existing = serverSocket
        if (running && existing != null && !existing.isClosed) {
            return actualPort
        }
        val loopback = InetAddress.getByName("127.0.0.1")
        val primary = ServerSocket()
        val ss = try {
            primary.apply {
                reuseAddress = true
                bind(InetSocketAddress(loopback, preferredPort), 50)
            }
        } catch (_: IOException) {
            IoUtil.closeQuietly(primary)
            val fallback = ServerSocket()
            try {
                fallback.apply {
                    reuseAddress = true
                    bind(InetSocketAddress(loopback, 0), 50)
                }
            } catch (e: IOException) {
                IoUtil.closeQuietly(fallback)
                throw e
            }
        }
        serverSocket = ss
        actualPort = ss.localPort
        running = true

        CdpConfigSeeder.writeDevToolsActivePort(filesDir, actualPort, browserWsPath)
        CdpConfigSeeder.ensureCd4aConfig(filesDir, cacheDir)

        acceptThread = Thread({
            while (running && !ss.isClosed) {
                try {
                    val client = ss.accept()
                    try {
                        executor.submit { handleClient(client) }
                    } catch (_: RejectedExecutionException) {
                        IoUtil.closeQuietly(client)
                    }
                } catch (_: IOException) {
                    if (!running) {
                        break
                    }
                }
            }
        }, "AgyCdpAccept").apply {
            isDaemon = true
            start()
        }
        return actualPort
    }

    @Synchronized
    fun stop() {
        stopped = true
        running = false
        activeBackendMode = "idle"
        IoUtil.closeQuietly(serverSocket)
        serverSocket = null
        actualPort = -1
        acceptThread?.interrupt()
        val socketsSnapshot = ArrayList(activeSockets)
        activeSockets.clear()
        for (s in socketsSnapshot) {
            IoUtil.closeQuietly(s)
        }
        executor.shutdownNow()
        wsPumpExecutor.shutdownNow()
        CdpConfigSeeder.removeDevToolsActivePort(filesDir)
    }

    fun getPort(): Int = actualPort

    fun getActiveBackendMode(): String = activeBackendMode

    private fun handleClient(client: Socket) {
        activeSockets.add(client)
        var upstream: Socket? = null
        try {
            client.soTimeout = 5000
            // Wrap ONCE in BufferedInputStream and pass across HTTP header -> body / WS handoff
            val clientIn = BufferedInputStream(client.getInputStream(), SOCKET_BUF_BYTES)
            val clientOut = client.getOutputStream()

            val req = readHttpHead(clientIn) ?: return
            if (req.hasInvalidDuplicateHeaders || req.hasTransferEncoding) {
                writeSimpleError(clientOut, 400, "Bad Request")
                return
            }
            val parts = req.startLine.split(" ")
            if (parts.size < 2) {
                writeSimpleError(clientOut, 400, "Bad Request")
                return
            }
            val method = parts[0].uppercase(Locale.US)
            val path = parts[1]
            val version = if (parts.size >= 3) parts[2] else "HTTP/1.1"

            // Reject ANY HTTP or WebSocket request carrying a non-empty browser Origin header (CSWSH/CSRF).
            if (req.hasNonEmptyOrigin) {
                writeSimpleError(clientOut, 403, "Forbidden: Origin header not allowed")
                return
            }
            // Validate Host header strictly matches 127.0.0.1[:port] or localhost[:port] (DNS rebinding).
            val hostHeader = getHeaderIgnoreCase(req.headers, "host")
            if (req.hostHeaderCount != 1 || !CdpJsonUtil.isAllowedLoopbackHostHeader(hostHeader)) {
                writeSimpleError(clientOut, 403, "Forbidden: invalid Host header")
                return
            }

            val qIdx = path.indexOf('?')
            val cleanPath = if (qIdx >= 0) path.substring(0, qIdx) else path
            val query = if (qIdx >= 0) path.substring(qIdx + 1) else ""

            val isWsUpgrade = "websocket".equals(getHeaderIgnoreCase(req.headers, "upgrade"), ignoreCase = true)
            var isAuthenticatedBrowserWs = false
            var normalizedPageWsPath: String? = null
            val isAuthenticatedHttp = !isWsUpgrade && CdpJsonUtil.constantTimeEquals(
                browserWsSecret,
                getHeaderIgnoreCase(req.headers, HEADER_CDP_TOKEN),
            )
            if (isWsUpgrade) {
                if (cleanPath.startsWith("/devtools/browser")) {
                    if (!CdpJsonUtil.constantTimeEquals(browserWsPath, cleanPath)) {
                        writeSimpleError(clientOut, 403, "Forbidden: invalid browser WebSocket path")
                        return
                    }
                    isAuthenticatedBrowserWs = true
                } else if (cleanPath.startsWith("/devtools/page/")) {
                    var tok = extractQueryParam(query, "token")
                    if (tok.isEmpty()) {
                        tok = getHeaderIgnoreCase(req.headers, HEADER_CDP_TOKEN) ?: ""
                    }
                    if (!CdpJsonUtil.constantTimeEquals(browserWsSecret, tok)) {
                        writeSimpleError(clientOut, 403, "Forbidden: missing or invalid CDP token")
                        return
                    }
                    normalizedPageWsPath = cleanPath
                } else {
                    writeSimpleError(clientOut, 404, "Unknown CDP WebSocket path")
                    return
                }
            } else {
                if ("/json/new" == cleanPath
                    || cleanPath.startsWith("/json/close/")
                    || cleanPath.startsWith("/json/activate/")
                ) {
                    if (!isAuthenticatedHttp) {
                        writeSimpleError(clientOut, 403, "Forbidden: missing or invalid CDP token")
                        return
                    }
                }
            }

            var bodyBytes = ByteArray(0)
            if (!isWsUpgrade) {
                val contentLen = parseContentLength(req.headers)
                if (contentLen > 1024 * 1024) {
                    writeSimpleError(clientOut, 413, "Payload Too Large")
                    return
                }
                if (contentLen > 0) {
                    bodyBytes = ByteArray(contentLen)
                    val read = IoUtil.readFully(clientIn, bodyBytes)
                    if (read < contentLen) {
                        return
                    }
                }
            }

            val target = resolveBackend()
            activeBackendMode = target.mode

            upstream = Socket().apply {
                connect(InetSocketAddress(InetAddress.getByName("127.0.0.1"), target.port), 2000)
                soTimeout = 5000
            }
            activeSockets.add(upstream)

            if (isWsUpgrade) {
                val upstreamPath = if (isAuthenticatedBrowserWs) {
                    target.externalBrowserWsPath ?: CdpConfigSeeder.WS_BROWSER_PATH
                } else {
                    normalizedPageWsPath ?: path
                }
                forwardWebSocket(
                    client, clientIn, clientOut, upstream, method, upstreamPath, version,
                    req.headers, target.port, target.adapterToken,
                )
                upstream = null // forwardWebSocket owns socket closing
                return
            }

            forwardHttp(
                clientOut, upstream, method, path, version, req.headers, bodyBytes,
                target.port, target.adapterToken, isAuthenticatedHttp,
            )
        } catch (e: IOException) {
            try {
                writeSimpleError(
                    client.getOutputStream(),
                    502,
                    "CDP backend unavailable: ${e.message ?: "io error"}",
                )
            } catch (_: IOException) {
            }
        } finally {
            upstream?.let { activeSockets.remove(it) }
            activeSockets.remove(client)
            IoUtil.closeQuietly(upstream)
            IoUtil.closeQuietly(client)
        }
    }

    @Throws(IOException::class)
    private fun resolveBackend(): BackendTarget {
        val extPort = CdpConfigSeeder.readExternalCdpPort(filesDir, CdpConfigSeeder.DEFAULT_EXTERNAL_CDP_PORT)
        if (extPort > 0 && extPort != actualPort) {
            val extBrowserWsPath = probeExternalCdp(extPort)
            if (extBrowserWsPath != null) {
                return BackendTarget(extPort, "external", extBrowserWsPath, null)
            }
        }
        val ep = backendResolver.resolveBuiltinEndpoint()
        return BackendTarget(ep.port, "builtin", null, ep.adapterToken)
    }

    @Throws(IOException::class)
    private fun forwardWebSocket(
        client: Socket,
        clientIn: InputStream,
        clientOut: OutputStream,
        upstream: Socket,
        method: String,
        upstreamPath: String,
        version: String,
        headers: Map<String, String>,
        targetPort: Int,
        adapterToken: String?,
    ) {
        try {
            val upstreamOut = upstream.getOutputStream()
            // Wrap ONCE in BufferedInputStream and preserve exact byte handoff into pipeWithFlush
            val upstreamIn = BufferedInputStream(upstream.getInputStream(), SOCKET_BUF_BYTES)

            val reqBuf = StringBuilder()
            reqBuf.append(method).append(' ').append(upstreamPath).append(' ').append(version).append("\r\n")
            var sentHost = false
            for ((k, v) in headers) {
                if (HEADER_CDP_TOKEN.equals(k, ignoreCase = true)
                    || HEADER_ADAPTER_TOKEN.equals(k, ignoreCase = true)
                ) {
                    continue
                }
                if ("host".equals(k, ignoreCase = true)) {
                    reqBuf.append("Host: 127.0.0.1:").append(targetPort).append("\r\n")
                    sentHost = true
                } else {
                    reqBuf.append(k).append(": ").append(v).append("\r\n")
                }
            }
            if (!sentHost) {
                reqBuf.append("Host: 127.0.0.1:").append(targetPort).append("\r\n")
            }
            if (!adapterToken.isNullOrEmpty()) {
                reqBuf.append(HEADER_ADAPTER_TOKEN).append(": ").append(adapterToken).append("\r\n")
            }
            reqBuf.append("\r\n")
            upstreamOut.write(reqBuf.toString().toByteArray(StandardCharsets.US_ASCII))
            upstreamOut.flush()

            val respHead = readHttpHead(upstreamIn)
            if (respHead == null) {
                writeSimpleError(clientOut, 502, "Empty WebSocket upgrade response")
                return
            }
            writeHttpHead(clientOut, respHead)
            if (!respHead.startLine.contains(" 101")) {
                val errBody = readHttpBody(upstreamIn, respHead.headers)
                if (errBody.isNotEmpty()) {
                    clientOut.write(errBody)
                    clientOut.flush()
                }
                return
            }

            client.soTimeout = 0
            upstream.soTimeout = 0

            val pump = try {
                wsPumpExecutor.submit {
                    try {
                        pipeWithFlush(upstreamIn, clientOut)
                    } catch (_: IOException) {
                    } finally {
                        IoUtil.closeQuietly(client)
                        IoUtil.closeQuietly(upstream)
                    }
                }
            } catch (_: RejectedExecutionException) {
                return
            }
            try {
                pipeWithFlush(clientIn, upstreamOut)
            } finally {
                pump.cancel(true)
            }
        } finally {
            activeSockets.remove(upstream)
            activeSockets.remove(client)
            IoUtil.closeQuietly(upstream)
            IoUtil.closeQuietly(client)
        }
    }

    @Throws(IOException::class)
    private fun forwardHttp(
        clientOut: OutputStream,
        upstream: Socket,
        method: String,
        path: String,
        version: String,
        headers: Map<String, String>,
        bodyBytes: ByteArray,
        targetPort: Int,
        adapterToken: String?,
        isAuthenticatedHttp: Boolean,
    ) {
        val upstreamOut = upstream.getOutputStream()
        val upstreamIn = BufferedInputStream(upstream.getInputStream(), SOCKET_BUF_BYTES)

        val reqBuf = StringBuilder()
        reqBuf.append(method).append(' ').append(path).append(' ').append(version).append("\r\n")
        for ((k, v) in headers) {
            if ("host".equals(k, ignoreCase = true)
                || "connection".equals(k, ignoreCase = true)
                || "accept-encoding".equals(k, ignoreCase = true)
                || HEADER_CDP_TOKEN.equals(k, ignoreCase = true)
                || HEADER_ADAPTER_TOKEN.equals(k, ignoreCase = true)
            ) {
                continue
            }
            reqBuf.append(k).append(": ").append(v).append("\r\n")
        }
        reqBuf.append("Host: 127.0.0.1:").append(targetPort).append("\r\n")
        if (!adapterToken.isNullOrEmpty()) {
            reqBuf.append(HEADER_ADAPTER_TOKEN).append(": ").append(adapterToken).append("\r\n")
        }
        reqBuf.append("Connection: close\r\n\r\n")

        upstreamOut.write(reqBuf.toString().toByteArray(StandardCharsets.US_ASCII))
        if (bodyBytes.isNotEmpty()) {
            upstreamOut.write(bodyBytes)
        }
        upstreamOut.flush()

        val respHead = readHttpHead(upstreamIn)
        if (respHead == null) {
            writeSimpleError(clientOut, 502, "Empty response from CDP backend")
            return
        }
        var respBody = readHttpBody(upstreamIn, respHead.headers)
        val isJsonEndpoint = path == "/json" || path.startsWith("/json/") || path.startsWith("/json?")
        if (isJsonEndpoint && respHead.startLine.contains(" 200") && respBody.isNotEmpty()) {
            val bodyStr = String(respBody, StandardCharsets.UTF_8)
            var rewritten = CdpJsonUtil.rewriteWebSocketHost(bodyStr, "127.0.0.1:$actualPort") ?: bodyStr
            if (!isAuthenticatedHttp && (path == "/json" || path == "/json/list" || path.startsWith("/json?") || path.startsWith("/json/list?"))) {
                rewritten = CdpJsonUtil.redactQueryFragmentsInTargetListJson(rewritten)
            }
            respBody = rewritten.toByteArray(StandardCharsets.UTF_8)
        }

        val outHead = StringBuilder()
        outHead.append(respHead.startLine).append("\r\n")
        for ((k, v) in respHead.headers) {
            if ("content-length".equals(k, ignoreCase = true)
                || "transfer-encoding".equals(k, ignoreCase = true)
                || "connection".equals(k, ignoreCase = true)
            ) {
                continue
            }
            outHead.append(k).append(": ").append(v).append("\r\n")
        }
        outHead.append("Content-Length: ").append(respBody.size).append("\r\n")
        outHead.append("Connection: close\r\n\r\n")

        clientOut.write(outHead.toString().toByteArray(StandardCharsets.US_ASCII))
        if (respBody.isNotEmpty()) {
            clientOut.write(respBody)
        }
        clientOut.flush()
    }

    companion object {
        const val HEADER_CDP_TOKEN: String = "X-Agy-Cdp-Token"
        const val HEADER_ADAPTER_TOKEN: String = "X-Agy-Cdp-Adapter-Token"
        private const val MAX_BODY_BYTES = 16 * 1024 * 1024
        private const val SOCKET_BUF_BYTES = 16 * 1024
        private const val MAX_ROUTER_THREADS = 32

        private fun probeExternalCdp(port: Int): String? {
            return try {
                Socket().use { sock ->
                    sock.connect(InetSocketAddress(InetAddress.getByName("127.0.0.1"), port), 150)
                    sock.soTimeout = 500
                    val out = sock.getOutputStream()
                    out.write(
                        "GET /json/version HTTP/1.1\r\nHost: 127.0.0.1:$port\r\nConnection: close\r\n\r\n"
                            .toByteArray(StandardCharsets.US_ASCII),
                    )
                    out.flush()

                    val input = BufferedInputStream(sock.getInputStream(), 8192)
                    val resp = readHttpHead(input)
                    if (resp == null || !resp.startLine.contains(" 200")) {
                        return null
                    }
                    val body = readHttpBody(input, resp.headers)
                    val json = String(body, StandardCharsets.UTF_8)
                    if (!json.contains("webSocketDebuggerUrl")) {
                        return null
                    }
                    CdpJsonUtil.extractWsPathFromVersionJson(json)
                }
            } catch (_: IOException) {
                null
            }
        }

        private fun extractQueryParam(query: String?, key: String?): String {
            if (query.isNullOrEmpty() || key == null) {
                return ""
            }
            val pairs = query.split("&")
            for (pair in pairs) {
                val eq = pair.indexOf('=')
                if (eq > 0 && key == pair.substring(0, eq)) {
                    return pair.substring(eq + 1)
                }
            }
            return ""
        }

        @Throws(IOException::class)
        private fun pipeWithFlush(inStream: InputStream, out: OutputStream) {
            val buf = ByteArray(16 * 1024)
            var n: Int
            while (inStream.read(buf).also { n = it } > 0) {
                out.write(buf, 0, n)
                out.flush()
            }
        }

        @Throws(IOException::class)
        private fun readHttpHead(inStream: InputStream): HttpMessageHead? {
            val startLine = readHeaderLine(inStream)
            if (startLine.isNullOrEmpty()) {
                return null
            }
            val headers = LinkedHashMap<String, String>()
            var hasNonEmptyOrigin = false
            var hostHeaderCount = 0
            var upgradeCount = 0
            var contentLengthCount = 0
            var transferEncodingCount = 0
            var headerLines = 0
            var line: String?
            while (readHeaderLine(inStream).also { line = it } != null && line!!.isNotEmpty()) {
                if (++headerLines > 128) {
                    throw IOException("Too many HTTP headers")
                }
                val cur = line
                val colon = cur.indexOf(':')
                if (colon > 0) {
                    val k = cur.substring(0, colon).trim()
                    val v = cur.substring(colon + 1).trim()
                    headers[k] = v
                    when {
                        "origin".equals(k, ignoreCase = true) && v.isNotEmpty() -> hasNonEmptyOrigin = true
                        "host".equals(k, ignoreCase = true) -> hostHeaderCount++
                        "upgrade".equals(k, ignoreCase = true) -> upgradeCount++
                        "content-length".equals(k, ignoreCase = true) -> contentLengthCount++
                        "transfer-encoding".equals(k, ignoreCase = true) -> transferEncodingCount++
                    }
                }
            }
            val hasInvalidDup = upgradeCount > 1 || contentLengthCount > 1 || transferEncodingCount > 1
            return HttpMessageHead(
                startLine,
                headers,
                hasNonEmptyOrigin,
                hostHeaderCount,
                hasInvalidDup,
                transferEncodingCount > 0,
            )
        }

        @Throws(IOException::class)
        private fun writeHttpHead(out: OutputStream, head: HttpMessageHead) {
            val sb = StringBuilder()
            sb.append(head.startLine).append("\r\n")
            for ((k, v) in head.headers) {
                sb.append(k).append(": ").append(v).append("\r\n")
            }
            sb.append("\r\n")
            out.write(sb.toString().toByteArray(StandardCharsets.US_ASCII))
            out.flush()
        }

        @Throws(IOException::class)
        private fun readHttpBody(inStream: InputStream, headers: Map<String, String>): ByteArray {
            val te = getHeaderIgnoreCase(headers, "transfer-encoding")
            if (te != null && te.lowercase(Locale.US).contains("chunked")) {
                return readChunkedBody(inStream)
            }
            val contentLen = parseContentLength(headers)
            if (contentLen == 0) {
                return ByteArray(0)
            }
            if (contentLen > 0) {
                if (contentLen > MAX_BODY_BYTES) {
                    throw IOException("HTTP payload exceeds limit ($contentLen bytes)")
                }
                val buf = ByteArray(contentLen)
                val read = IoUtil.readFully(inStream, buf)
                return if (read == contentLen) buf else buf.copyOf(read)
            }
            val out = ByteArrayOutputStream()
            val buf = ByteArray(8192)
            var n: Int
            while (inStream.read(buf).also { n = it } != -1) {
                if (out.size() + n > MAX_BODY_BYTES) {
                    throw IOException("HTTP payload exceeds limit")
                }
                out.write(buf, 0, n)
            }
            return out.toByteArray()
        }

        @Throws(IOException::class)
        private fun readChunkedBody(inStream: InputStream): ByteArray {
            val out = ByteArrayOutputStream()
            while (true) {
                val sizeLine = readHeaderLine(inStream)
                    ?: throw EOFException("Unexpected EOF in chunked body")
                val semi = sizeLine.indexOf(';')
                val hex = (if (semi >= 0) sizeLine.substring(0, semi) else sizeLine).trim()
                if (hex.isEmpty()) {
                    continue
                }
                val chunkLen = try {
                    hex.toInt(16)
                } catch (e: NumberFormatException) {
                    throw IOException("Invalid chunk size: $hex", e)
                }
                if (chunkLen < 0 || chunkLen > MAX_BODY_BYTES - out.size()) {
                    throw IOException("Chunked payload invalid or too large")
                }
                if (chunkLen == 0) {
                    var trailer: String?
                    while (readHeaderLine(inStream).also { trailer = it } != null && trailer!!.isNotEmpty()) {
                        // consume trailers
                    }
                    break
                }
                val chunk = ByteArray(chunkLen)
                val read = IoUtil.readFully(inStream, chunk)
                if (read < chunkLen) {
                    throw EOFException("Truncated chunk")
                }
                out.write(chunk)
                readHeaderLine(inStream) // trailing CRLF
            }
            return out.toByteArray()
        }

        private fun parseContentLength(headers: Map<String, String>): Int {
            val v = getHeaderIgnoreCase(headers, "content-length")
            if (v.isNullOrEmpty()) {
                return -1
            }
            return try {
                v.trim().toInt()
            } catch (_: NumberFormatException) {
                -1
            }
        }

        private fun getHeaderIgnoreCase(headers: Map<String, String>?, key: String): String? {
            if (headers == null) {
                return null
            }
            for ((k, v) in headers) {
                if (key.equals(k, ignoreCase = true)) {
                    return v
                }
            }
            return null
        }

        @Throws(IOException::class)
        private fun readHeaderLine(inStream: InputStream): String? {
            val baos = ByteArrayOutputStream(128)
            var totalBytes = 0
            var b: Int
            while (inStream.read().also { b = it } != -1) {
                if (b == '\n'.code) {
                    break
                }
                if (++totalBytes > 16 * 1024) {
                    throw IOException("HTTP header line exceeds 16 KiB limit")
                }
                if (b != '\r'.code) {
                    baos.write(b)
                }
            }
            if (b == -1 && totalBytes == 0) {
                return null
            }
            return String(baos.toByteArray(), StandardCharsets.US_ASCII)
        }

        @Throws(IOException::class)
        private fun writeSimpleError(out: OutputStream, status: Int, msg: String) {
            val body = msg.toByteArray(StandardCharsets.UTF_8)
            val reason = when (status) {
                400 -> "Bad Request"
                403 -> "Forbidden"
                404 -> "Not Found"
                413 -> "Payload Too Large"
                else -> "Bad Gateway"
            }
            val head = "HTTP/1.1 $status $reason\r\n" +
                "Content-Type: text/plain; charset=utf-8\r\n" +
                "Content-Length: ${body.size}\r\n" +
                "Connection: close\r\n\r\n"
            out.write(head.toByteArray(StandardCharsets.US_ASCII))
            out.write(body)
            out.flush()
        }
    }
}

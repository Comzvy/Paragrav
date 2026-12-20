package com.paragrav.browser

import android.net.LocalSocket
import android.net.LocalSocketAddress
import android.os.Process
import android.util.Log
import com.paragrav.remote.RelayCodec
import com.paragrav.remote.RelayWebSocket
import com.paragrav.util.IoUtil
import org.json.JSONArray
import org.json.JSONObject
import java.io.BufferedInputStream
import java.io.ByteArrayOutputStream
import java.io.EOFException
import java.io.IOException
import java.io.InputStream
import java.io.OutputStream
import java.net.InetAddress
import java.net.InetSocketAddress
import java.net.ServerSocket
import java.net.Socket
import java.net.URLDecoder
import java.nio.charset.StandardCharsets
import java.util.Collections
import java.util.Locale
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.LinkedBlockingQueue
import java.util.concurrent.RejectedExecutionException
import java.util.concurrent.ThreadLocalRandom
import java.util.concurrent.ThreadPoolExecutor
import java.util.concurrent.TimeUnit

/**
 * Runs inside the `:browser` process on an ephemeral loopback port.
 * Bridges TCP HTTP/WebSocket CDP requests to the process's own
 * `@webview_devtools_remote_<pid>` abstract Unix socket, adding
 * `/json/new`, `/json/close`, `/json/activate`, and browser-level `Target`/`Browser`
 * WebSocket shims via [CdpWsInterceptor].
 */
class AgentBrowserCdpAdapter(
    private val tabManager: AgentBrowserTabManager,
) {

    class LocalDevToolsClient {
        private val socketName: String = "webview_devtools_remote_${Process.myPid()}"

        @Throws(IOException::class)
        fun connect(): LocalSocket {
            val sock = LocalSocket()
            sock.connect(LocalSocketAddress(socketName, LocalSocketAddress.Namespace.ABSTRACT))
            sock.soTimeout = 5000
            return sock
        }

        @Throws(IOException::class)
        internal fun httpGet(path: String): HttpResponse {
            connect().use { sock ->
                val out = sock.outputStream
                val input = BufferedInputStream(sock.inputStream, SOCKET_BUF_BYTES)
                val req = "GET $path HTTP/1.1\r\n" +
                    "Host: localhost\r\n" +
                    "Connection: close\r\n\r\n"
                out.write(req.toByteArray(StandardCharsets.US_ASCII))
                out.flush()
                val head = readHttpHead(input)
                    ?: throw IOException("Empty response from @$socketName")
                val body = readHttpBody(input, head.headers)
                return HttpResponse(head, body)
            }
        }

        @Throws(IOException::class)
        fun httpGetBody(path: String): String {
            val resp = httpGet(path)
            return String(resp.body, StandardCharsets.UTF_8)
        }
    }

    internal class HttpHead(
        val startLine: String,
        val headers: Map<String, String>,
        val hasNonEmptyOrigin: Boolean,
        val hostHeaderCount: Int,
        val hasInvalidDuplicateHeaders: Boolean = false,
        val hasTransferEncoding: Boolean = false,
    )

    private val activeSockets: MutableSet<Socket> = Collections.newSetFromMap(ConcurrentHashMap())

    internal class HttpResponse(
        val head: HttpHead,
        val body: ByteArray,
    )

    private val localClient = LocalDevToolsClient()
    private val adapterToken: String = CdpJsonUtil.generateHexToken(32)
    private val executor: ThreadPoolExecutor = ThreadPoolExecutor(
        MAX_ADAPTER_THREADS,
        MAX_ADAPTER_THREADS,
        30L,
        TimeUnit.SECONDS,
        LinkedBlockingQueue(64),
        CdpJsonUtil.namedDaemonFactory("AgyBrowserAdapter"),
    ).apply { allowCoreThreadTimeOut(true) }

    // Dedicated pool for WebSocket upstream reader pumps so client handler threads never
    // self-deadlock waiting for companion pump threads in the same bounded executor.
    private val wsPumpExecutor: ThreadPoolExecutor = ThreadPoolExecutor(
        MAX_ADAPTER_THREADS,
        MAX_ADAPTER_THREADS,
        30L,
        TimeUnit.SECONDS,
        LinkedBlockingQueue(64),
        CdpJsonUtil.namedDaemonFactory("AgyBrowserAdapterPump"),
    ).apply { allowCoreThreadTimeOut(true) }

    @Volatile
    private var running: Boolean = false

    @Volatile
    private var port: Int = -1

    private var serverSocket: ServerSocket? = null
    private var acceptThread: Thread? = null

    fun getAdapterToken(): String = adapterToken

    fun getLocalClient(): LocalDevToolsClient = localClient

    @Synchronized
    @Throws(IOException::class)
    fun start(): Int {
        val existing = serverSocket
        if (running && existing != null && !existing.isClosed) {
            return port
        }
        val ss = ServerSocket()
        try {
            ss.reuseAddress = true
            ss.bind(InetSocketAddress(InetAddress.getByName("127.0.0.1"), 0), 50)
        } catch (e: IOException) {
            IoUtil.closeQuietly(ss)
            throw e
        }
        serverSocket = ss
        port = ss.localPort
        running = true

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
        }, "AgyBrowserAdapterAccept").apply {
            isDaemon = true
            start()
        }
        Log.i(TAG, "Listening on 127.0.0.1:$port")
        return port
    }

    @Synchronized
    fun stop() {
        running = false
        IoUtil.closeQuietly(serverSocket)
        acceptThread?.interrupt()
        val socketsSnapshot = ArrayList(activeSockets)
        activeSockets.clear()
        for (s in socketsSnapshot) {
            IoUtil.closeQuietly(s)
        }
        executor.shutdownNow()
        wsPumpExecutor.shutdownNow()
    }

    fun getPort(): Int = port

    private fun handleClient(client: Socket) {
        activeSockets.add(client)
        try {
            client.soTimeout = 5000
            // Wrap ONCE in BufferedInputStream so HTTP headers -> WS frames preserve exact byte handoff
            val clientIn = BufferedInputStream(client.getInputStream(), SOCKET_BUF_BYTES)
            val clientOut = client.getOutputStream()

            val req = readHttpHead(clientIn) ?: return
            if (req.hasInvalidDuplicateHeaders || req.hasTransferEncoding) {
                writeTextResponse(clientOut, 400, "Bad Request", "text/plain", "Bad Request")
                return
            }
            val parts = req.startLine.split(" ")
            if (parts.size < 2) {
                writeTextResponse(clientOut, 400, "Bad Request", "text/plain", "Bad Request")
                return
            }
            val fullPath = parts[1]
            val qIdx = fullPath.indexOf('?')
            val path = if (qIdx >= 0) fullPath.substring(0, qIdx) else fullPath
            val query = if (qIdx >= 0) fullPath.substring(qIdx + 1) else ""

            // Reject ANY HTTP or WebSocket request carrying a non-empty browser Origin header (CSWSH/CSRF).
            if (req.hasNonEmptyOrigin) {
                writeTextResponse(clientOut, 403, "Forbidden", "text/plain", "Forbidden: Origin header not allowed")
                return
            }
            // Validate Host header strictly matches 127.0.0.1[:port] or localhost[:port] (DNS rebinding).
            val rawHost = getHeaderIgnoreCase(req.headers, "host")
            if (req.hostHeaderCount != 1 || !CdpJsonUtil.isAllowedLoopbackHostHeader(rawHost)) {
                writeTextResponse(clientOut, 403, "Forbidden", "text/plain", "Forbidden: invalid Host header")
                return
            }
            val advertisedHost = rawHost!!.trim()

            val isWs = "websocket".equals(getHeaderIgnoreCase(req.headers, "upgrade"), ignoreCase = true)
            val providedToken = getHeaderIgnoreCase(req.headers, CdpLoopbackProxyCore.HEADER_ADAPTER_TOKEN)
            val hasValidHeaderToken = CdpJsonUtil.constantTimeEquals(adapterToken, providedToken)
            val isSecretBrowserWsPath = isWs
                && CdpJsonUtil.constantTimeEquals("/devtools/browser/$adapterToken", path)
            if (!hasValidHeaderToken && !isSecretBrowserWsPath) {
                writeTextResponse(
                    clientOut, 403, "Forbidden", "text/plain",
                    "Forbidden: unauthorized CDP adapter request",
                )
                return
            }

            if (isWs) {
                if ("/devtools/browser" == path || "/devtools/browser/" == path || isSecretBrowserWsPath) {
                    handleBrowserWebSocket(client, clientIn, clientOut, req.headers)
                } else if (path.startsWith("/devtools/page/")) {
                    handlePageWebSocket(client, clientIn, clientOut, fullPath, req.headers)
                } else {
                    writeTextResponse(clientOut, 404, "Not Found", "text/plain", "Unknown CDP WS path")
                }
                return
            }

            when {
                "/json/version" == path -> handleJsonVersion(clientOut, advertisedHost)
                "/json" == path || "/json/list" == path -> handleJsonList(clientOut, advertisedHost)
                "/json/new" == path -> handleJsonNew(clientOut, query, advertisedHost)
                path.startsWith("/json/close/") -> {
                    val id = path.substring("/json/close/".length)
                    val ok = tabManager.closeTabByTargetId(id, localClient)
                    writeTextResponse(
                        clientOut,
                        if (ok) 200 else 404,
                        if (ok) "OK" else "Not Found",
                        "text/plain",
                        if (ok) "Target is closing" else "No such target id",
                    )
                }
                path.startsWith("/json/activate/") -> {
                    val id = path.substring("/json/activate/".length)
                    tabManager.activateTabByTargetId(id, localClient)
                    writeTextResponse(clientOut, 200, "OK", "text/plain", "Target activated")
                }
                "/json/protocol" == path -> {
                    val resp = localClient.httpGet("/json/protocol")
                    writeJsonResponse(clientOut, resp.head.startLine, String(resp.body, StandardCharsets.UTF_8))
                }
                else -> writeTextResponse(clientOut, 404, "Not Found", "text/plain", "Not Found")
            }
        } catch (e: IOException) {
            try {
                writeTextResponse(
                    client.getOutputStream(), 502, "Bad Gateway", "text/plain",
                    e.message ?: "CDP adapter error",
                )
            } catch (_: IOException) {
            }
        } finally {
            activeSockets.remove(client)
            IoUtil.closeQuietly(client)
        }
    }

    @Throws(IOException::class)
    private fun handleJsonVersion(clientOut: OutputStream, advertisedHost: String) {
        val resp = localClient.httpGet("/json/version")
        val body = String(resp.body, StandardCharsets.UTF_8)
        var rewritten = CdpJsonUtil.rewriteWebSocketHost(body, advertisedHost) ?: body
        if (!CdpJsonUtil.hasTopLevelKey(rewritten, "webSocketDebuggerUrl")) {
            try {
                val obj = JSONObject(rewritten)
                obj.put("webSocketDebuggerUrl", "ws://$advertisedHost/devtools/browser")
                rewritten = obj.toString()
            } catch (_: Exception) {
            }
        }
        writeJsonResponse(clientOut, resp.head.startLine, rewritten)
    }

    @Throws(IOException::class)
    private fun handleJsonList(clientOut: OutputStream, advertisedHost: String) {
        tabManager.ensureAtLeastOneTab()
        val resp = localClient.httpGet("/json/list")
        tabManager.syncMissingTargetIds(localClient)
        val body = String(resp.body, StandardCharsets.UTF_8)
        val rewritten = CdpJsonUtil.rewriteWebSocketHost(body, advertisedHost) ?: body
        writeJsonResponse(clientOut, resp.head.startLine, rewritten)
    }

    @Throws(IOException::class)
    private fun handleJsonNew(clientOut: OutputStream, query: String?, advertisedHost: String) {
        var url = "about:blank"
        if (!query.isNullOrEmpty()) {
            url = try {
                URLDecoder.decode(query, "UTF-8")
            } catch (_: Exception) {
                query
            }
            if (url.isEmpty()) {
                url = "about:blank"
            }
        }
        if (CdpJsonUtil.isProtectedPasswordManagerUrl(url)) {
            writeTextResponse(
                clientOut, 403, "Forbidden", "text/plain",
                "Blocked access to protected password manager domain",
            )
            return
        }
        if (!CdpJsonUtil.isAllowedNavigationUrl(url)) {
            writeTextResponse(clientOut, 403, "Forbidden", "text/plain", "Disallowed URL scheme")
            return
        }
        val newId = tabManager.createTargetAndAwaitId(url, localClient)
        val listBody = localClient.httpGetBody("/json/list")
        var foundJson: String? = null
        try {
            val arr = JSONArray(listBody)
            for (i in 0 until arr.length()) {
                val obj = arr.optJSONObject(i) ?: continue
                if (newId == obj.optString("id", "")) {
                    foundJson = obj.toString()
                    break
                }
            }
        } catch (_: Exception) {
        }
        val finalJson = if (foundJson == null) {
            "{\"id\":${CdpJsonUtil.escapeString(newId)}" +
                ",\"type\":\"page\",\"url\":${CdpJsonUtil.escapeString(url)}" +
                ",\"webSocketDebuggerUrl\":\"ws://$advertisedHost/devtools/page/$newId\"}"
        } else {
            CdpJsonUtil.rewriteWebSocketHost(foundJson, advertisedHost) ?: foundJson
        }
        writeJsonResponse(clientOut, "HTTP/1.1 200 OK", finalJson)
    }

    @Throws(IOException::class)
    private fun handleBrowserWebSocket(
        client: Socket,
        clientIn: InputStream,
        clientOut: OutputStream,
        clientHeaders: Map<String, String>,
    ) {
        tabManager.ensureAtLeastOneTab()
        tabManager.syncMissingTargetIds(localClient)

        var upstream: LocalSocket? = null
        try {
            upstream = localClient.connect()
            val upstreamOut = upstream.outputStream
            val upstreamIn = BufferedInputStream(upstream.inputStream, SOCKET_BUF_BYTES)

            val keyBytes = ByteArray(16)
            ThreadLocalRandom.current().nextBytes(keyBytes)
            val wsKey = RelayCodec.base64Encode(keyBytes)

            val upgradeReq = "GET /devtools/browser HTTP/1.1\r\n" +
                "Host: localhost\r\n" +
                "Upgrade: websocket\r\n" +
                "Connection: Upgrade\r\n" +
                "Sec-WebSocket-Key: $wsKey\r\n" +
                "Sec-WebSocket-Version: 13\r\n\r\n"
            upstreamOut.write(upgradeReq.toByteArray(StandardCharsets.US_ASCII))
            upstreamOut.flush()

            val upstreamResp = readHttpHead(upstreamIn)
            if (upstreamResp == null || !upstreamResp.startLine.contains(" 101")) {
                writeTextResponse(
                    clientOut, 502, "Bad Gateway", "text/plain",
                    "Upstream /devtools/browser rejected WebSocket upgrade",
                )
                return
            }
            if (!RelayWebSocket.performServerHandshake(clientOut, clientHeaders)) {
                writeTextResponse(clientOut, 400, "Bad Request", "text/plain", "Missing Sec-WebSocket-Key")
                return
            }

            client.soTimeout = 0
            upstream.soTimeout = 0

            val actions = object : CdpWsInterceptor.TabActions {
                @Throws(IOException::class)
                override fun createTarget(url: String): String =
                    tabManager.createTargetAndAwaitId(url, localClient)

                override fun closeTarget(targetId: String): Boolean =
                    tabManager.closeTabByTargetId(targetId, localClient)

                override fun activateTarget(targetId: String) {
                    tabManager.activateTabByTargetId(targetId, localClient)
                }

                override fun getViewportSize(): IntArray = tabManager.getViewportSize()

                override fun resizeViewport(width: Int, height: Int) {
                    tabManager.resizeViewport(width, height)
                }
            }

            CdpWsInterceptor.bridgeBrowserWebSocket(
                clientIn, clientOut, upstreamIn, upstreamOut, actions, wsPumpExecutor,
            )
        } finally {
            IoUtil.closeQuietly(upstream)
            IoUtil.closeQuietly(client)
        }
    }

    @Throws(IOException::class)
    private fun handlePageWebSocket(
        client: Socket,
        clientIn: InputStream,
        clientOut: OutputStream,
        path: String,
        headers: Map<String, String>,
    ) {
        val cleanPath = path.substringBefore('?')
        val pageId = cleanPath.removePrefix("/devtools/page/").trim()
        val initialUrl = lookupPageUrlBestEffort(pageId)

        var upstream: LocalSocket? = null
        try {
            upstream = localClient.connect()
            val upstreamOut = upstream.outputStream
            val upstreamIn = BufferedInputStream(upstream.inputStream, SOCKET_BUF_BYTES)

            val keyBytes = ByteArray(16)
            ThreadLocalRandom.current().nextBytes(keyBytes)
            val wsKey = RelayCodec.base64Encode(keyBytes)

            val upgradeReq = "GET $cleanPath HTTP/1.1\r\n" +
                "Host: localhost\r\n" +
                "Upgrade: websocket\r\n" +
                "Connection: Upgrade\r\n" +
                "Sec-WebSocket-Key: $wsKey\r\n" +
                "Sec-WebSocket-Version: 13\r\n\r\n"
            upstreamOut.write(upgradeReq.toByteArray(StandardCharsets.US_ASCII))
            upstreamOut.flush()

            val respHead = readHttpHead(upstreamIn)
            if (respHead == null || !respHead.startLine.contains(" 101")) {
                writeTextResponse(
                    clientOut, 502, "Bad Gateway", "text/plain",
                    "Upstream $cleanPath rejected WebSocket upgrade",
                )
                return
            }
            if (!RelayWebSocket.performServerHandshake(clientOut, headers)) {
                writeTextResponse(clientOut, 400, "Bad Request", "text/plain", "Missing Sec-WebSocket-Key")
                return
            }

            client.soTimeout = 0
            upstream.soTimeout = 0

            // Enforce the exact same CDP security guardrails on direct /devtools/page/<id> WS
            // connections as /devtools/browser (URL allowlist, password vault block, paste block,
            // upload path filtering).
            CdpWsInterceptor.bridgePageWebSocket(
                clientIn, clientOut, upstreamIn, upstreamOut, initialUrl, wsPumpExecutor,
            )
        } finally {
            IoUtil.closeQuietly(upstream)
            IoUtil.closeQuietly(client)
        }
    }

    private fun lookupPageUrlBestEffort(pageId: String): String {
        if (pageId.isEmpty()) return "about:blank"
        return try {
            val listBody = localClient.httpGetBody("/json/list")
            val arr = JSONArray(listBody)
            for (i in 0 until arr.length()) {
                val obj = arr.optJSONObject(i) ?: continue
                if (pageId == obj.optString("id", "")) {
                    val u = obj.optString("url", "")
                    if (u.isNotEmpty()) return u
                }
            }
            "about:blank"
        } catch (_: Exception) {
            "about:blank"
        }
    }

    companion object {
        private const val TAG = "AgentBrowserAdapter"
        private const val MAX_BODY_BYTES = 16 * 1024 * 1024
        private const val SOCKET_BUF_BYTES = 16 * 1024
        private const val MAX_ADAPTER_THREADS = 32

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
        private fun writeJsonResponse(out: OutputStream, statusLine: String?, json: String) {
            val bytes = json.toByteArray(StandardCharsets.UTF_8)
            val line = if (!statusLine.isNullOrEmpty()) statusLine else "HTTP/1.1 200 OK"
            val head = "$line\r\n" +
                "Content-Type: application/json; charset=UTF-8\r\n" +
                "Content-Length: ${bytes.size}\r\n" +
                "Connection: close\r\n\r\n"
            out.write(head.toByteArray(StandardCharsets.US_ASCII))
            out.write(bytes)
            out.flush()
        }

        @Throws(IOException::class)
        private fun writeTextResponse(
            out: OutputStream,
            code: Int,
            reason: String,
            contentType: String,
            bodyText: String?,
        ) {
            val bytes = (bodyText ?: "").toByteArray(StandardCharsets.UTF_8)
            val head = "HTTP/1.1 $code $reason\r\n" +
                "Content-Type: $contentType; charset=utf-8\r\n" +
                "Content-Length: ${bytes.size}\r\n" +
                "Connection: close\r\n\r\n"
            out.write(head.toByteArray(StandardCharsets.US_ASCII))
            out.write(bytes)
            out.flush()
        }

        @Throws(IOException::class)
        private fun readHttpHead(inStream: InputStream): HttpHead? {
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
            return HttpHead(
                startLine,
                headers,
                hasNonEmptyOrigin,
                hostHeaderCount,
                hasInvalidDup,
                transferEncodingCount > 0,
            )
        }

        @Throws(IOException::class)
        private fun readHttpBody(inStream: InputStream, headers: Map<String, String>): ByteArray {
            val te = getHeaderIgnoreCase(headers, "transfer-encoding")
            if (te != null && te.lowercase(Locale.US).contains("chunked")) {
                val out = ByteArrayOutputStream()
                while (true) {
                    val sizeLine = readHeaderLine(inStream)
                        ?: throw EOFException("Unexpected EOF in chunked body")
                    val semi = sizeLine.indexOf(';')
                    val hex = (if (semi >= 0) sizeLine.substring(0, semi) else sizeLine).trim()
                    if (hex.isEmpty()) {
                        continue
                    }
                    val len = try {
                        hex.toInt(16)
                    } catch (e: NumberFormatException) {
                        throw IOException("Invalid chunk size: $hex", e)
                    }
                    if (len < 0 || len > MAX_BODY_BYTES - out.size()) {
                        throw IOException("Chunked payload invalid or too large")
                    }
                    if (len == 0) {
                        var trailer: String?
                        while (readHeaderLine(inStream).also { trailer = it } != null && trailer!!.isNotEmpty()) {
                        }
                        break
                    }
                    val chunk = ByteArray(len)
                    val read = IoUtil.readFully(inStream, chunk)
                    if (read < len) {
                        throw EOFException("Truncated chunk")
                    }
                    out.write(chunk)
                    readHeaderLine(inStream)
                }
                return out.toByteArray()
            }
            val cl = getHeaderIgnoreCase(headers, "content-length")
            if (!cl.isNullOrEmpty()) {
                try {
                    val len = cl.trim().toInt()
                    if (len == 0) {
                        return ByteArray(0)
                    }
                    if (len > 0) {
                        if (len > MAX_BODY_BYTES) {
                            throw IOException("HTTP payload exceeds limit ($len bytes)")
                        }
                        val buf = ByteArray(len)
                        val read = IoUtil.readFully(inStream, buf)
                        return if (read == len) buf else buf.copyOf(read)
                    }
                } catch (_: NumberFormatException) {
                }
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

        private fun getHeaderIgnoreCase(headers: Map<String, String>, key: String): String? {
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
    }
}

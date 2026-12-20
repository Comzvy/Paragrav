package com.paragrav.remote

import android.content.Context
import android.util.Log
import com.paragrav.runtime.RuntimeConfig
import com.paragrav.theme.AmbientThemeConfig
import com.paragrav.theme.AmbientThemePrefs
import com.paragrav.theme.ThemeColors
import com.paragrav.theme.ThemeManager
import com.paragrav.ui.touch.TouchMotionHelper
import com.paragrav.util.AssetReader
import com.paragrav.util.MimeTypes
import org.json.JSONObject
import java.io.BufferedInputStream
import java.io.ByteArrayOutputStream
import java.io.File
import java.io.FileInputStream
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
import java.util.concurrent.ExecutorService
import java.util.concurrent.LinkedBlockingQueue
import java.util.concurrent.RejectedExecutionException
import java.util.concurrent.ThreadPoolExecutor
import java.util.concurrent.TimeUnit
import java.util.regex.Matcher
import java.util.regex.Pattern

/**
 * Embedded loopback HTTP + RFC 6455 WebSocket server strictly on 127.0.0.1.
 *
 * Serves our bundled assets/web/ UI on an isolated origin (default port 45262)
 * with isRemoteControl=true and multiplexes all unary & streaming ConnectRPC
 * calls over a single WebSocket connection (/_agy_relay/ws) to Google's
 * Paragrav Remote Control Relay API via [RemoteRelayClient].
 */
class RemoteRelayServer {

    private val appContext: Context?
    private val webDirOverride: File?
    private val preferredPort: Int
    private val relayClient: RemoteRelayClient?
    private val relayToken: String
    private val bootToken: String
    private val sessionCookieToken: String

    private val allActiveStreams: MutableSet<RemoteRelayClient.CancelHandle> =
        Collections.newSetFromMap(ConcurrentHashMap())
    private val activeSockets: MutableSet<Socket> =
        Collections.newSetFromMap(ConcurrentHashMap())
    private val activeDirectUpstreamSockets: MutableSet<Socket> =
        Collections.newSetFromMap(ConcurrentHashMap())

    private var connExecutor: ExecutorService? = null
    private var rpcExecutor: ExecutorService? = null
    private var serverSocket: ServerSocket? = null
    private var acceptThread: Thread? = null

    @Volatile
    private var running: Boolean = false

    @Volatile
    private var stopped: Boolean = false

    @Volatile
    private var boundPort: Int = 0

    @Volatile
    private var activeTargetUuid: String = ""

    @Volatile
    private var activeTargetName: String = "Desktop"

    @Volatile
    private var activeSessionId: String = ""

    @Volatile
    private var activeDirectTarget: RemoteDesktopManager.DirectRemoteTarget? = null

    @Volatile
    private var remoteBridgeToken: String = ""

    @Volatile
    private var hostThemeMode: String = "system"

    @Volatile
    private var resolvedTheme: String = "light"

    @Volatile
    private var systemTheme: String = "light"

    @Volatile
    private var ambientThemeJson: String = AmbientThemeConfig.DEFAULT.toJson()

    @Volatile
    private var desktopAmbientThemeJson: String? = null

    constructor(appContext: Context, relayClient: RemoteRelayClient?) {
        this.appContext = appContext.applicationContext
        this.webDirOverride = null
        this.preferredPort = PRIMARY_PORT
        this.relayClient = relayClient
        this.relayToken = RelayCodec.randomHex(32)
        this.bootToken = RelayCodec.randomHex(32)
        this.sessionCookieToken = RelayCodec.randomHex(32)
        this.ambientThemeJson = AmbientThemePrefs.load(this.appContext).toJson()
    }

    /** Internal constructor for unit testing without an Android Context. */
    internal constructor(webDirOverride: File?, relayClient: RemoteRelayClient?, preferredPort: Int) {
        this.appContext = null
        this.webDirOverride = webDirOverride
        this.preferredPort = preferredPort
        this.relayClient = relayClient
        this.relayToken = RelayCodec.randomHex(32)
        this.bootToken = RelayCodec.randomHex(32)
        this.sessionCookieToken = RelayCodec.randomHex(32)
    }

    @Synchronized
    @Throws(IOException::class)
    fun start(): Int {
        if (stopped) {
            throw IOException("RemoteRelayServer has been stopped")
        }
        val existing = serverSocket
        if (running && boundPort > 0 && existing != null && !existing.isClosed) {
            return boundPort
        }
        val ss = bindLoopbackSocket()
        serverSocket = ss
        boundPort = ss.localPort
        running = true

        connExecutor = ThreadPoolExecutor(
            MAX_CONN_THREADS,
            MAX_CONN_THREADS,
            30L,
            TimeUnit.SECONDS,
            LinkedBlockingQueue(96),
            RelayCodec.namedDaemonFactory("AgyRelayConn"),
        ).apply { allowCoreThreadTimeOut(true) }

        rpcExecutor = ThreadPoolExecutor(
            MAX_RPC_THREADS,
            MAX_RPC_THREADS,
            30L,
            TimeUnit.SECONDS,
            LinkedBlockingQueue(128),
            RelayCodec.namedDaemonFactory("AgyRelayRpc"),
        ).apply { allowCoreThreadTimeOut(true) }

        acceptThread = Thread({
            while (running && !ss.isClosed) {
                try {
                    val sock = ss.accept()
                    sock.tcpNoDelay = true
                    activeSockets.add(sock)
                    val exec = connExecutor
                    if (exec != null && !exec.isShutdown) {
                        try {
                            exec.submit { handleConnection(sock) }
                        } catch (_: RejectedExecutionException) {
                            activeSockets.remove(sock)
                            closeQuietly(sock)
                        }
                    } else {
                        activeSockets.remove(sock)
                        closeQuietly(sock)
                    }
                } catch (_: IOException) {
                    if (!running) break
                }
            }
        }, "AgyRelayAccept").apply {
            isDaemon = true
            start()
        }

        logInfo("RemoteRelayServer listening on http://127.0.0.1:$boundPort")
        return boundPort
    }

    @Synchronized
    fun stop() {
        stopped = true
        running = false
        cancelAllActiveStreams()
        for (s in activeSockets) {
            closeQuietly(s)
        }
        activeSockets.clear()
        serverSocket?.let {
            try {
                it.close()
            } catch (_: Throwable) {
            }
        }
        serverSocket = null
        acceptThread?.interrupt()
        acceptThread = null
        connExecutor?.shutdownNow()
        connExecutor = null
        rpcExecutor?.shutdownNow()
        rpcExecutor = null
        boundPort = 0
    }

    fun isRunning(): Boolean = running && boundPort > 0

    fun getPort(): Int = boundPort

    fun getOrigin(): String = if (boundPort > 0) "http://127.0.0.1:$boundPort" else ""

    fun getRelayToken(): String = relayToken

    fun getBootToken(): String = bootToken

    internal fun getSessionCookieToken(): String = sessionCookieToken

    fun setActiveTarget(
        uuid: String?,
        name: String?,
        sessionId: String?,
        bridgeToken: String?,
        theme: ThemeManager?,
    ) {
        val nextUuid = uuid?.trim() ?: ""
        if (nextUuid != this.activeTargetUuid) {
            this.desktopAmbientThemeJson = null
        }
        this.activeDirectTarget = null
        this.activeTargetUuid = nextUuid
        this.activeTargetName = if (!name.isNullOrBlank()) name.trim() else "Desktop"
        this.activeSessionId = sessionId ?: ""
        this.remoteBridgeToken = bridgeToken ?: ""
        updateTheme(theme)
    }

    /**
     * Activates account-free Direct / LAN / Tunnel reverse-proxy mode against a paired
     * Paragrav Desktop `RemoteHost` without requiring Google OAuth or Cloud Relay.
     */
    fun setActiveDirectTarget(
        target: RemoteDesktopManager.DirectRemoteTarget,
        name: String?,
        sessionId: String?,
        bridgeToken: String?,
        theme: ThemeManager?,
    ) {
        if (target.id != this.activeTargetUuid) {
            this.desktopAmbientThemeJson = null
        }
        this.activeDirectTarget = target
        this.activeTargetUuid = target.id
        this.activeTargetName = if (!name.isNullOrBlank()) name.trim() else target.defaultName
        this.activeSessionId = sessionId ?: ""
        this.remoteBridgeToken = bridgeToken ?: ""
        updateTheme(theme)
    }

    fun getActiveDirectTarget(): RemoteDesktopManager.DirectRemoteTarget? = activeDirectTarget

    fun clearActiveDirectTarget() {
        this.activeDirectTarget = null
    }

    fun setDesktopAmbientThemeJson(rawJson: String?) {
        if (rawJson.isNullOrBlank()) {
            this.desktopAmbientThemeJson = null
            return
        }
        try {
            val normalized = RemoteDesktopAiConfigClient.parseNormalizedAmbientThemeJson(JSONObject(rawJson.trim()))
            if (normalized != null) {
                this.desktopAmbientThemeJson = normalized
            }
        } catch (_: Throwable) {
        }
    }

    fun clearDesktopAmbientTheme() {
        this.desktopAmbientThemeJson = null
    }

    internal fun getEffectiveAmbientThemeJson(): String = desktopAmbientThemeJson ?: ambientThemeJson

    fun updateTheme(theme: ThemeManager?) {
        if (theme == null) return
        val mode = theme.mode()
        this.hostThemeMode = when (mode) {
            ThemeColors.MODE_DARK -> "dark"
            ThemeColors.MODE_LIGHT -> "light"
            else -> "system"
        }
        this.resolvedTheme = theme.getTheme()
        this.systemTheme = theme.getSystemTheme()
        this.ambientThemeJson = AmbientThemePrefs.load(this.appContext).toJson()
    }

    fun cancelAllActiveStreams() {
        for (h in allActiveStreams) {
            try {
                h.cancel()
            } catch (_: Throwable) {
            }
        }
        allActiveStreams.clear()
        for (s in activeDirectUpstreamSockets) {
            closeQuietly(s)
        }
        activeDirectUpstreamSockets.clear()
    }

    @Throws(IOException::class)
    private fun bindLoopbackSocket(): ServerSocket {
        val candidates = if (preferredPort > 0) {
            intArrayOf(preferredPort, FALLBACK_PORT, 0)
        } else {
            intArrayOf(0)
        }
        var last: IOException? = null
        for (port in candidates) {
            val ss = ServerSocket()
            try {
                ss.reuseAddress = true
                ss.bind(InetSocketAddress(InetAddress.getByName("127.0.0.1"), port), 64)
                return ss
            } catch (e: IOException) {
                try {
                    ss.close()
                } catch (_: IOException) {
                }
                last = e
            }
        }
        throw last ?: IOException("Cannot bind RemoteRelayServer loopback socket")
    }

    private fun handleConnection(sock: Socket) {
        try {
            sock.soTimeout = 15_000
            val input = BufferedInputStream(sock.getInputStream(), 16 * 1024)
            val out = sock.getOutputStream()

            val requestLine = readAsciiLine(input)
            if (requestLine.isNullOrEmpty()) {
                return
            }
            val parts = requestLine.split(" ")
            if (parts.size < 2) {
                writeSimpleHttp(out, 400, "Bad Request", "text/plain", "Bad Request")
                return
            }
            val method = parts[0]
            val rawTarget = parts[1]

            val headers = HashMap<String, String>()
            var hostHeaderCount = 0
            var hasDisallowedOrigin = false
            var line: String?
            while (readAsciiLine(input).also { line = it } != null && line!!.isNotEmpty()) {
                val cur = line
                val colon = cur.indexOf(':')
                if (colon > 0) {
                    val k = cur.substring(0, colon).trim().lowercase(Locale.US)
                    val v = cur.substring(colon + 1).trim()
                    if (k == "cookie" && headers.containsKey("cookie")) {
                        headers["cookie"] = headers["cookie"] + "; " + v
                    } else {
                        headers[k] = v
                    }
                    if (k == "host") {
                        hostHeaderCount++
                    } else if (k == "origin" && !isAllowedRelayOrigin(v, boundPort)) {
                        hasDisallowedOrigin = true
                    }
                }
            }

            if (hostHeaderCount != 1 || !isAllowedLoopbackHost(headers["host"])) {
                writeSimpleHttp(out, 403, "Forbidden", "text/plain", "Forbidden: invalid Host header")
                return
            }

            var path = rawTarget
            var query = ""
            val qIdx = rawTarget.indexOf('?')
            if (qIdx >= 0) {
                path = rawTarget.substring(0, qIdx)
                query = rawTarget.substring(qIdx + 1)
            }

            if ("/_agy_relay/health" == path) {
                writeSimpleHttp(out, 200, "OK", "application/json", "{\"ok\":true}")
                return
            }

            val directTarget = activeDirectTarget
            if (directTarget != null) {
                handleDirectProxyConnection(
                    sock = sock,
                    input = input,
                    out = out,
                    method = method,
                    rawTarget = rawTarget,
                    path = path,
                    query = query,
                    headers = headers,
                    hasDisallowedOrigin = hasDisallowedOrigin,
                    directTarget = directTarget,
                )
                return
            }

            if ("/_agy_relay/ws" == path) {
                handleWebSocketUpgrade(sock, input, out, headers, query, hasDisallowedOrigin)
                return
            }
            if (!"GET".equals(method, ignoreCase = true) && !"HEAD".equals(method, ignoreCase = true)) {
                writeSimpleHttp(out, 405, "Method Not Allowed", "text/plain", "Method Not Allowed")
                return
            }
            val headOnly = "HEAD".equals(method, ignoreCase = true)
            if ("/" == path || "/index.html" == path) {
                serveInjectedIndexHtml(out, headOnly, headers, query, hasDisallowedOrigin)
            } else {
                serveStaticAsset(out, path, headOnly)
            }
        } catch (t: Throwable) {
            logDebug("Connection closed: ${t.message}")
        } finally {
            activeSockets.remove(sock)
            closeQuietly(sock)
        }
    }

    @Throws(IOException::class)
    private fun handleDirectProxyConnection(
        sock: Socket,
        input: BufferedInputStream,
        out: OutputStream,
        method: String,
        rawTarget: String,
        path: String,
        query: String,
        headers: Map<String, String>,
        hasDisallowedOrigin: Boolean,
        directTarget: RemoteDesktopManager.DirectRemoteTarget,
    ) {
        if (hasDisallowedOrigin || !isAllowedRelayOrigin(headers["origin"], boundPort)) {
            writeSimpleHttp(out, 403, "Forbidden", "text/plain", "Forbidden: invalid Origin")
            return
        }
        if (headers.containsKey("content-length") && headers.containsKey("transfer-encoding")) {
            writeSimpleHttp(out, 400, "Bad Request", "text/plain", "Bad Request: conflicting framing headers")
            return
        }

        val validCookie = hasValidSessionCookie(headers["cookie"], sessionCookieToken)
        val isWsUpgrade = "websocket".equals(headers["upgrade"]?.trim(), ignoreCase = true)
        if (isWsUpgrade) {
            if (!validCookie) {
                writeSimpleHttp(out, 403, "Forbidden", "text/plain", "Forbidden: session cookie required")
                return
            }
            DirectRemoteClient.proxyWebSocket(
                target = directTarget,
                rawTarget = rawTarget,
                clientHeaders = headers,
                clientSock = sock,
                clientInput = input,
                clientOut = out,
                sessionId = activeSessionId,
                activeSockets = activeDirectUpstreamSockets,
            )
            return
        }

        val isMainDoc = ("GET".equals(method, ignoreCase = true) || "HEAD".equals(method, ignoreCase = true)) &&
            (path == "/" || path == "/index.html" || path == "/__paragrav_standalone")
        val providedBoot = if (isMainDoc) extractQueryParam(query, "boot") else ""
        val validBoot = isMainDoc && constantTimeEquals(bootToken, providedBoot)

        if (!validCookie && !validBoot) {
            writeSimpleHttp(out, 403, "Forbidden", "text/plain", "Forbidden")
            return
        }

        val relayOrigin = "http://127.0.0.1:$boundPort"
        val relayWsOrigin = "ws://127.0.0.1:$boundPort"
        val bootSnippet = if (isMainDoc) buildDirectBootInjectSnippet(directTarget) else ""
        val cookieToSet = if (validBoot) sessionCookieToken else null

        DirectRemoteClient.proxyHttp(
            target = directTarget,
            method = method,
            rawTarget = rawTarget,
            clientHeaders = headers,
            clientInput = input,
            clientOut = out,
            relayOrigin = relayOrigin,
            relayWsOrigin = relayWsOrigin,
            rewriteHtml = isMainDoc,
            bootInjectSnippet = bootSnippet,
            setSessionCookieValue = cookieToSet,
            sessionId = activeSessionId,
            activeSockets = activeDirectUpstreamSockets,
        )
    }

    private fun buildDirectBootInjectSnippet(target: RemoteDesktopManager.DirectRemoteTarget): String {
        val origin = "http://127.0.0.1:$boundPort"
        val targetJson = "{\"uuid\":" + quoteJsonString(target.id) +
            ",\"name\":" + quoteJsonString(activeTargetName) +
            ",\"sessionId\":" + quoteJsonString(activeSessionId) +
            ",\"mode\":\"direct\"" +
            ",\"relayOrigin\":" + quoteJsonString(origin) +
            ",\"directOrigin\":" + quoteJsonString(target.origin) +
            "}"
        val safeInsetsBoot = try {
            if (TouchMotionHelper.isEdgeToEdgeActive()) {
                TouchMotionHelper.buildSafeInsetsJs(TouchMotionHelper.getLastSafeBottomCssPx())
            } else {
                ""
            }
        } catch (_: Throwable) {
            ""
        }
        return "<style id=\"agy-direct-remote-guard\">html[data-agy-direct-remote=\"true\"] #agy-desktop-remote-host-panel{display:none!important}</style>" +
            "<script>(function(){" +
            "window.__AG_DIRECT_REMOTE__=true;" +
            "window.__AG_LAN_REMOTE_CLIENT__=true;" +
            "window.__AG_REMOTE_TARGET__=$targetJson;" +
            "window.__AG_REMOTE_BRIDGE_TOKEN__=${quoteJsonString(remoteBridgeToken)};" +
            "window.__AG_HOST_THEME__=${quoteJsonString(hostThemeMode)};" +
            "window.__AG_RESOLVED_THEME__=${quoteJsonString(resolvedTheme)};" +
            "window.__AG_SYSTEM_THEME__=${quoteJsonString(systemTheme)};" +
            safeInsetsBoot +
            "})();</script>"
    }

    @Throws(IOException::class)
    private fun handleWebSocketUpgrade(
        sock: Socket,
        input: InputStream,
        out: OutputStream,
        headers: Map<String, String>,
        query: String,
        hasDisallowedOrigin: Boolean,
    ) {
        if (hasDisallowedOrigin || !isAllowedRelayOrigin(headers["origin"], boundPort)) {
            writeSimpleHttp(out, 403, "Forbidden", "text/plain", "Forbidden: invalid Origin")
            return
        }
        val token = extractQueryParam(query, "token")
        if (!constantTimeEquals(relayToken, token)) {
            writeSimpleHttp(out, 403, "Forbidden", "text/plain", "Unauthorized relay token")
            return
        }
        val upgrade = headers["upgrade"]
        if (upgrade == null || !"websocket".equals(upgrade.trim(), ignoreCase = true)) {
            writeSimpleHttp(out, 400, "Bad Request", "text/plain", "Expected WebSocket upgrade")
            return
        }
        if (!RelayWebSocket.performServerHandshake(out, headers)) {
            writeSimpleHttp(out, 400, "Bad Request", "text/plain", "Missing Sec-WebSocket-Key")
            return
        }

        // Long-lived multiplexed WebSocket: disable idle read timeout.
        sock.soTimeout = 0
        val writeLock = Any()
        val connStreams = ConcurrentHashMap<Int, RemoteRelayClient.CancelHandle>()
        val wsReader = RelayWebSocket.FrameReader(input)

        try {
            while (running && !sock.isClosed) {
                val frame = wsReader.readFrame() ?: break
                when (frame.opcode) {
                    RelayWebSocket.OP_CLOSE -> {
                        synchronized(writeLock) {
                            try {
                                RelayWebSocket.writeCloseFrame(out, 1000, "bye")
                            } catch (_: Throwable) {
                            }
                        }
                        break
                    }
                    RelayWebSocket.OP_PING -> {
                        synchronized(writeLock) {
                            RelayWebSocket.writePongFrame(out, frame.payload)
                        }
                    }
                    RelayWebSocket.OP_PONG -> Unit
                    RelayWebSocket.OP_TEXT -> dispatchWsMessage(frame.text(), out, writeLock, connStreams)
                }
            }
        } finally {
            for (h in connStreams.values) {
                try {
                    h.cancel()
                } catch (_: Throwable) {
                }
                allActiveStreams.remove(h)
            }
            connStreams.clear()
        }
    }

    private fun dispatchWsMessage(
        text: String,
        out: OutputStream,
        writeLock: Any,
        connStreams: ConcurrentHashMap<Int, RemoteRelayClient.CancelHandle>,
    ) {
        val msg = try {
            JSONObject(text)
        } catch (_: Exception) {
            return
        }
        val type = msg.optString("type", "")
        val id = msg.optInt("id", -1)
        if (id < 0) {
            return
        }
        if ("cancel" == type) {
            val h = connStreams.remove(id)
            if (h != null) {
                allActiveStreams.remove(h)
                h.cancel()
            }
            return
        }

        val client = relayClient ?: return
        val targetUuid = msg.optString("targetUuid", activeTargetUuid).trim()
        val rpcPath = msg.optString("path", "").trim()
        val reqHeaders = jsonObjectToMap(msg.optJSONObject("headers"))
        val bodyBytes = RelayCodec.base64Decode(msg.optString("bodyB64", ""))

        val exec = rpcExecutor
        if (exec == null || exec.isShutdown) {
            return
        }

        try {
            if ("unary" == type) {
                exec.submit {
                    val res = client.proxyCommand(targetUuid, rpcPath, reqHeaders, bodyBytes)
                    if (res.ok) {
                        sendWsData(out, writeLock, id, res.payload, res.headers)
                    } else {
                        sendWsError(out, writeLock, id, res.status, res.canonicalCode, res.errorText)
                    }
                }
            } else if ("stream" == type) {
                val handle = RemoteRelayClient.CancelHandle()
                connStreams.put(id, handle)?.let { previous ->
                    allActiveStreams.remove(previous)
                    try {
                        previous.cancel()
                    } catch (_: Throwable) {
                    }
                }
                allActiveStreams.add(handle)
                try {
                    exec.submit {
                        try {
                            client.streamProxyCommand(
                                targetUuid,
                                rpcPath,
                                reqHeaders,
                                bodyBytes,
                                object : RemoteRelayClient.StreamListener {
                                    @Throws(IOException::class)
                                    override fun onChunk(payload: ByteArray, headers: Map<String, String>) {
                                        if (handle.isCancelled()) return
                                        sendWsDataOrThrow(out, writeLock, id, payload, headers)
                                    }

                                    @Throws(IOException::class)
                                    override fun onDone() {
                                        if (handle.isCancelled()) return
                                        sendWsDone(out, writeLock, id)
                                    }

                                    override fun onError(status: Int, canonicalCode: Int, errorText: String?) {
                                        if (handle.isCancelled()) return
                                        sendWsError(out, writeLock, id, status, canonicalCode, errorText)
                                    }
                                },
                                handle,
                            )
                        } finally {
                            connStreams.remove(id, handle)
                            allActiveStreams.remove(handle)
                        }
                    }
                } catch (_: RejectedExecutionException) {
                    connStreams.remove(id, handle)
                    allActiveStreams.remove(handle)
                    sendWsError(out, writeLock, id, 503, 14, "Relay RPC queue saturated")
                }
            }
        } catch (_: RejectedExecutionException) {
            sendWsError(out, writeLock, id, 503, 14, "Relay RPC queue saturated")
        }
    }

    @Throws(IOException::class)
    private fun serveInjectedIndexHtml(
        out: OutputStream,
        headOnly: Boolean,
        headers: Map<String, String>,
        query: String,
        hasDisallowedOrigin: Boolean,
    ) {
        if (hasDisallowedOrigin || !isAllowedRelayOrigin(headers["origin"], boundPort)) {
            writeSimpleHttp(out, 403, "Forbidden", "text/plain", "Forbidden")
            return
        }
        val providedBoot = extractQueryParam(query, "boot")
        val validBoot = constantTimeEquals(bootToken, providedBoot)
        val validCookie = hasValidSessionCookie(headers["cookie"], sessionCookieToken)
        if (!validBoot && !validCookie) {
            writeSimpleHttp(out, 403, "Forbidden", "text/plain", "Forbidden")
            return
        }

        val html = readWebIndexHtml()
        if (html == null) {
            writeSimpleHttp(out, 500, "Internal Server Error", "text/plain", "web/index.html missing")
            return
        }
        val origin = "http://127.0.0.1:$boundPort"
        val wsUrl = "ws://127.0.0.1:$boundPort/_agy_relay/ws?token=$relayToken"
        val csp = "default-src 'self' $origin https: data: blob:; " +
            "script-src 'self' 'unsafe-inline' 'unsafe-eval' blob: data:; " +
            "style-src 'self' 'unsafe-inline' https:; " +
            "img-src 'self' $origin https: data: blob:; " +
            "font-src 'self' https: data:; " +
            "media-src 'self' https: data: blob:; " +
            "connect-src 'self' $origin http://localhost:* http://127.0.0.1:* ws://127.0.0.1:$boundPort https: wss: ws:; " +
            "frame-src 'self' https: http://localhost:* http://127.0.0.1:* data: blob:; " +
            "worker-src 'self' blob: data:; object-src 'none'; base-uri 'self'"

        var appVer = ""
        var coreVer = ""
        try {
            appVer = RuntimeConfig.APP_VERSION_NAME
            coreVer = RuntimeConfig.CORE_VERSION
        } catch (_: Throwable) {
        }

        val configJson = "{\"productName\":\"Paragrav\"" +
            ",\"isRemoteControl\":true" +
            ",\"appVersion\":" + quoteJsonString(appVer) +
            ",\"coreVersion\":" + quoteJsonString(coreVer) +
            ",\"theme\":" + quoteJsonString(resolvedTheme) +
            "}"

        val targetJson = "{\"uuid\":" + quoteJsonString(activeTargetUuid) +
            ",\"name\":" + quoteJsonString(activeTargetName) +
            ",\"sessionId\":" + quoteJsonString(activeSessionId) +
            ",\"wsUrl\":" + quoteJsonString(wsUrl) +
            ",\"relayOrigin\":" + quoteJsonString(origin) +
            "}"

        val safeInsetsBoot = if (TouchMotionHelper.isEdgeToEdgeActive()) {
            TouchMotionHelper.buildSafeInsetsJs(TouchMotionHelper.getLastSafeBottomCssPx())
        } else {
            ""
        }
        val boot = "<meta http-equiv=\"Content-Security-Policy\" content=\"$csp\">" +
            "<script>(function(){" +
            "window.__APP_CONFIG__=$configJson;" +
            "window.__AG_REMOTE_TARGET__=$targetJson;" +
            "window.__AG_REMOTE_BRIDGE_TOKEN__=${quoteJsonString(remoteBridgeToken)};" +
            "window.__AG_HOST_THEME__=${quoteJsonString(hostThemeMode)};" +
            "window.__AG_RESOLVED_THEME__=${quoteJsonString(resolvedTheme)};" +
            "window.__AG_SYSTEM_THEME__=${quoteJsonString(systemTheme)};" +
            "window.__AG_AMBIENT_THEME__=${getEffectiveAmbientThemeJson()};" +
            safeInsetsBoot +
            "})();</script>"

        val headIdx = html.indexOf("<head>")
        var injected = if (headIdx >= 0) {
            val at = headIdx + "<head>".length
            html.substring(0, at) + "\n" + boot + html.substring(at)
        } else {
            boot + html
        }
        val nonce = if (relayToken.length >= 8) relayToken.substring(0, 8) else "1"
        injected = appendVersionToLocalAssetTags(injected, nonce)

        val bytes = injected.toByteArray(StandardCharsets.UTF_8)
        val header = StringBuilder()
        header.append("HTTP/1.1 200 OK\r\n")
        header.append("Content-Type: text/html; charset=UTF-8\r\n")
        header.append("Cache-Control: no-store\r\n")
        if (validBoot) {
            header.append("Set-Cookie: ").append(SESSION_COOKIE_NAME).append('=').append(sessionCookieToken)
                .append("; HttpOnly; SameSite=Strict; Path=/\r\n")
        }
        header.append("Content-Length: ").append(bytes.size).append("\r\n")
        header.append("Connection: close\r\n\r\n")
        out.write(header.toString().toByteArray(StandardCharsets.US_ASCII))
        if (!headOnly) {
            out.write(bytes)
        }
        out.flush()
    }

    @Throws(IOException::class)
    private fun serveStaticAsset(out: OutputStream, path: String, headOnly: Boolean) {
        val relPath = if (path.startsWith("/")) path.substring(1) else path
        if (!isSafeRelativeAssetPath(relPath)) {
            writeSimpleHttp(out, 404, "Not Found", "text/plain", "Not Found")
            return
        }
        val fileName = relPath.substringAfterLast('/')
        val mime = MimeTypes.getMimeType(fileName)
        val contentType = if (MimeTypes.isTextMime(mime)) "$mime; charset=UTF-8" else mime
        val noCache = relPath.startsWith("generated/")
            || relPath.endsWith(".js")
            || relPath.endsWith(".css")
            || relPath.endsWith(".html")
        val cacheHeader = if (noCache) {
            "no-cache, no-store, must-revalidate"
        } else {
            "public, max-age=31536000, immutable"
        }

        val webDir = resolveWebDir()
        if (webDir != null) {
            val target = File(webDir, relPath)
            val insideRoot = try {
                val canonicalWeb = webDir.canonicalPath
                val canonicalTarget = target.canonicalPath
                canonicalTarget.startsWith(canonicalWeb + File.separator) || canonicalTarget == canonicalWeb
            } catch (_: IOException) {
                writeSimpleHttp(out, 404, "Not Found", "text/plain", "Not Found")
                return
            }
            if (!insideRoot) {
                writeSimpleHttp(out, 403, "Forbidden", "text/plain", "Forbidden")
                return
            }
            if (target.isFile && target.canRead()) {
                val len = target.length()
                val header = "HTTP/1.1 200 OK\r\n" +
                    "Content-Type: $contentType\r\n" +
                    "Cache-Control: $cacheHeader\r\n" +
                    "Content-Length: $len\r\n" +
                    "Connection: close\r\n\r\n"
                out.write(header.toByteArray(StandardCharsets.US_ASCII))
                if (!headOnly) {
                    BufferedInputStream(FileInputStream(target), 64 * 1024).use { fis ->
                        val buf = ByteArray(32 * 1024)
                        var n: Int
                        while (fis.read(buf).also { n = it } != -1) {
                            out.write(buf, 0, n)
                        }
                    }
                }
                out.flush()
                return
            }
        }

        // Fallback to packaged APK assets/web/<relPath> when filesDir/web has not
        // finished extracting yet (mirrors readWebIndexHtml() fallback).
        val apkBytes = readApkWebAssetBytes(relPath)
        if (apkBytes == null) {
            writeSimpleHttp(out, 404, "Not Found", "text/plain", "Not Found")
            return
        }
        val header = "HTTP/1.1 200 OK\r\n" +
            "Content-Type: $contentType\r\n" +
            "Cache-Control: $cacheHeader\r\n" +
            "Content-Length: ${apkBytes.size}\r\n" +
            "Connection: close\r\n\r\n"
        out.write(header.toByteArray(StandardCharsets.US_ASCII))
        if (!headOnly) {
            out.write(apkBytes)
        }
        out.flush()
    }

    private fun readApkWebAssetBytes(relPath: String): ByteArray? {
        val ctx = appContext ?: return null
        return try {
            ctx.assets.open("web/$relPath").use { input ->
                val baos = ByteArrayOutputStream()
                val buf = ByteArray(32 * 1024)
                var n: Int
                while (input.read(buf).also { n = it } != -1) {
                    baos.write(buf, 0, n)
                }
                baos.toByteArray()
            }
        } catch (_: Throwable) {
            null
        }
    }

    private fun resolveWebDir(): File? {
        if (webDirOverride != null) {
            return webDirOverride
        }
        return appContext?.let { File(it.filesDir, "web") }
    }

    private fun readWebIndexHtml(): String? {
        val webDir = resolveWebDir()
        if (webDir != null) {
            val diskIndex = File(webDir, "index.html")
            if (diskIndex.isFile && diskIndex.canRead()) {
                try {
                    FileInputStream(diskIndex).use { input ->
                        val bos = ByteArrayOutputStream()
                        val buf = ByteArray(8192)
                        var n: Int
                        while (input.read(buf).also { n = it } != -1) {
                            bos.write(buf, 0, n)
                        }
                        return String(bos.toByteArray(), StandardCharsets.UTF_8)
                    }
                } catch (_: IOException) {
                }
            }
        }
        return appContext?.let { AssetReader.readString(it, "web/index.html") }
    }

    companion object {
        private const val TAG = "RemoteRelayServer"
        const val PRIMARY_PORT: Int = 45262
        const val FALLBACK_PORT: Int = 45264
        internal const val SESSION_COOKIE_NAME: String = "agy_remote_session"

        private const val MAX_CONN_THREADS = 48
        private const val MAX_RPC_THREADS = 32

        private fun sendWsData(
            out: OutputStream,
            writeLock: Any,
            id: Int,
            chunk: ByteArray?,
            headers: Map<String, String>?,
        ) {
            try {
                sendWsDataOrThrow(out, writeLock, id, chunk, headers)
            } catch (_: Throwable) {
            }
        }

        @Throws(IOException::class)
        private fun sendWsDataOrThrow(
            out: OutputStream,
            writeLock: Any,
            id: Int,
            chunk: ByteArray?,
            headers: Map<String, String>?,
        ) {
            try {
                val obj = JSONObject()
                obj.put("type", "data")
                obj.put("id", id)
                obj.put("chunkB64", RelayCodec.base64Encode(chunk))
                if (!headers.isNullOrEmpty()) {
                    val hObj = JSONObject()
                    for ((k, v) in headers) {
                        hObj.put(k, v)
                    }
                    obj.put("headers", hObj)
                }
                val json = obj.toString()
                synchronized(writeLock) {
                    RelayWebSocket.writeTextFrame(out, json)
                }
            } catch (ioe: IOException) {
                throw ioe
            } catch (e: Exception) {
                throw IOException("Failed to serialize WS data frame", e)
            }
        }

        private fun sendWsDone(out: OutputStream, writeLock: Any, id: Int) {
            try {
                val obj = JSONObject()
                obj.put("type", "done")
                obj.put("id", id)
                synchronized(writeLock) {
                    RelayWebSocket.writeTextFrame(out, obj.toString())
                }
            } catch (_: Throwable) {
            }
        }

        private fun sendWsError(
            out: OutputStream,
            writeLock: Any,
            id: Int,
            status: Int,
            canonicalCode: Int,
            errorText: String?,
        ) {
            try {
                val obj = JSONObject()
                obj.put("type", "error")
                obj.put("id", id)
                obj.put("status", status)
                if (canonicalCode in 1..16) {
                    obj.put("canonicalCode", canonicalCode)
                }
                obj.put("errorText", errorText ?: "HTTP $status")
                synchronized(writeLock) {
                    RelayWebSocket.writeTextFrame(out, obj.toString())
                }
            } catch (_: Throwable) {
            }
        }

        @Throws(IOException::class)
        private fun writeSimpleHttp(
            out: OutputStream,
            code: Int,
            reason: String,
            contentType: String,
            body: String?,
        ) {
            val bytes = body?.toByteArray(StandardCharsets.UTF_8) ?: ByteArray(0)
            val resp = "HTTP/1.1 $code $reason\r\n" +
                "Content-Type: $contentType; charset=UTF-8\r\n" +
                "Content-Length: ${bytes.size}\r\n" +
                "Connection: close\r\n\r\n"
            out.write(resp.toByteArray(StandardCharsets.US_ASCII))
            out.write(bytes)
            out.flush()
        }

        @Throws(IOException::class)
        private fun readAsciiLine(inStream: InputStream): String? {
            val bos = ByteArrayOutputStream(128)
            var b: Int
            while (inStream.read().also { b = it } != -1) {
                if (b == '\n'.code) {
                    break
                }
                if (b != '\r'.code) {
                    bos.write(b)
                    if (bos.size() > 8192) {
                        throw IOException("HTTP header line too long")
                    }
                }
            }
            if (b == -1 && bos.size() == 0) {
                return null
            }
            return String(bos.toByteArray(), StandardCharsets.US_ASCII)
        }

        private fun extractQueryParam(query: String?, key: String?): String {
            if (query.isNullOrEmpty() || key == null) return ""
            val pairs = query.split("&")
            for (pair in pairs) {
                val eq = pair.indexOf('=')
                if (eq > 0 && key == pair.substring(0, eq)) {
                    return try {
                        URLDecoder.decode(pair.substring(eq + 1), "UTF-8")
                    } catch (_: Exception) {
                        pair.substring(eq + 1)
                    }
                }
            }
            return ""
        }

        private fun jsonObjectToMap(obj: JSONObject?): Map<String, String> {
            val map = HashMap<String, String>()
            if (obj == null) return map
            val keys = obj.keys()
            while (keys.hasNext()) {
                val k = keys.next()
                if (k != null) {
                    map[k.lowercase(Locale.US)] = obj.optString(k, "")
                }
            }
            return map
        }

        @JvmStatic
        internal fun isAllowedLoopbackHost(hostHeader: String?): Boolean {
            if (hostHeader == null) {
                return false
            }
            val h = hostHeader.trim().lowercase(Locale.US)
            if (h.isEmpty()) {
                return false
            }
            for (i in 0 until h.length) {
                val c = h[i]
                if (c.code <= 0x20 || c.code >= 0x7f) {
                    return false
                }
            }
            val colon = h.indexOf(':')
            if (colon < 0) {
                return h == "127.0.0.1" || h == "localhost"
            }
            if (h.indexOf(':', colon + 1) >= 0) {
                return false
            }
            val host = h.substring(0, colon)
            val portStr = h.substring(colon + 1)
            if (host != "127.0.0.1" && host != "localhost") {
                return false
            }
            if (portStr.isEmpty() || portStr.length > 5) {
                return false
            }
            for (i in 0 until portStr.length) {
                val c = portStr[i]
                if (c < '0' || c > '9') {
                    return false
                }
            }
            val port = portStr.toInt()
            return port in 1..65535
        }

        @JvmStatic
        internal fun isAllowedRelayOrigin(originHeader: String?, port: Int): Boolean {
            if (originHeader == null) {
                return true
            }
            val o = originHeader.trim().lowercase(Locale.US)
            if (o.isEmpty()) {
                return true
            }
            if (port <= 0) {
                return false
            }
            return o == "http://127.0.0.1:$port" || o == "http://localhost:$port"
        }

        private val LOCAL_ASSET_TAG_PATTERN: Pattern = Pattern.compile(
            "(<(?:script|link)\\b[^>]*?\\b(?:src|href)\\s*=\\s*)([\"'])(\\./[^\"']+)\\2",
            Pattern.CASE_INSENSITIVE,
        )

        @JvmStatic
        internal fun isSafeRelativeAssetPath(relPath: String?): Boolean {
            if (relPath.isNullOrEmpty()) return false
            if (relPath.startsWith("/") || relPath.endsWith("/")) return false
            if (relPath.contains("..") || relPath.contains('\\')) return false
            for (i in relPath.indices) {
                val c = relPath[i].code
                if (c < 0x20 || c == 0x7F) return false
            }
            return true
        }

        @JvmStatic
        internal fun appendVersionToLocalAssetTags(html: String, versionToken: String): String {
            if (html.isEmpty() || versionToken.isEmpty()) return html
            val matcher = LOCAL_ASSET_TAG_PATTERN.matcher(html)
            val sb = StringBuffer(html.length + 128)
            while (matcher.find()) {
                val prefix = matcher.group(1) ?: ""
                val quote = matcher.group(2) ?: "\""
                val url = matcher.group(3) ?: ""
                val hashIdx = url.indexOf('#')
                val base = if (hashIdx >= 0) url.substring(0, hashIdx) else url
                val frag = if (hashIdx >= 0) url.substring(hashIdx) else ""
                val alreadyVersioned = base.contains("?v=") || base.contains("&v=")
                val nextUrl = if (alreadyVersioned) {
                    url
                } else {
                    val sep = if (base.contains('?')) "&" else "?"
                    "$base${sep}v=$versionToken$frag"
                }
                matcher.appendReplacement(sb, Matcher.quoteReplacement("$prefix$quote$nextUrl$quote"))
            }
            matcher.appendTail(sb)
            return sb.toString()
        }

        @JvmStatic
        internal fun hasValidSessionCookie(cookieHeader: String?, expectedToken: String?): Boolean {
            if (cookieHeader.isNullOrEmpty() || expectedToken.isNullOrEmpty()) {
                return false
            }
            val pairs = cookieHeader.split(";")
            for (pair in pairs) {
                val trimmed = pair.trim()
                val eq = trimmed.indexOf('=')
                if (eq > 0) {
                    val name = trimmed.substring(0, eq).trim()
                    val value = trimmed.substring(eq + 1).trim()
                    if (SESSION_COOKIE_NAME == name && constantTimeEquals(expectedToken, value)) {
                        return true
                    }
                }
            }
            return false
        }

        private fun quoteJsonString(s: String?): String {
            if (s == null) {
                return "\"\""
            }
            val sb = StringBuilder(s.length + 2)
            sb.append('"')
            for (i in 0 until s.length) {
                val c = s[i]
                when (c) {
                    '"' -> sb.append("\\\"")
                    '\\' -> sb.append("\\\\")
                    '<' -> sb.append("\\u003c")
                    '>' -> sb.append("\\u003e")
                    '\b' -> sb.append("\\b")
                    '\u000C' -> sb.append("\\f")
                    '\n' -> sb.append("\\n")
                    '\r' -> sb.append("\\r")
                    '\t' -> sb.append("\\t")
                    else -> {
                        if (c.code < 0x20) {
                            sb.append("\\u")
                            RelayCodec.appendHexLower4(sb, c.code)
                        } else {
                            sb.append(c)
                        }
                    }
                }
            }
            sb.append('"')
            return sb.toString()
        }

        private fun logInfo(msg: String) {
            try {
                Log.i(TAG, msg)
            } catch (_: Throwable) {
            }
        }

        private fun logDebug(msg: String) {
            try {
                Log.d(TAG, msg)
            } catch (_: Throwable) {
            }
        }

        private fun constantTimeEquals(a: String?, b: String?): Boolean {
            if (a == null || b == null || a.length != b.length) return false
            var diff = 0
            for (i in 0 until a.length) {
                diff = diff or (a[i].code xor b[i].code)
            }
            return diff == 0
        }

        private fun closeQuietly(s: Socket?) {
            if (s == null) return
            try {
                s.close()
            } catch (_: Throwable) {
            }
        }
    }
}

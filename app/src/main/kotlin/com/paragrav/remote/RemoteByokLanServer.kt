package com.paragrav.remote

import android.content.Context
import android.util.Log
import com.paragrav.ai.CloudCodeHybridProxy
import com.paragrav.core.CoreServerService
import com.paragrav.core.WakeLockHolder
import java.io.BufferedInputStream
import java.io.ByteArrayOutputStream
import java.io.IOException
import java.io.InputStream
import java.io.OutputStream
import java.net.Inet4Address
import java.net.InetAddress
import java.net.InetSocketAddress
import java.net.NetworkInterface
import java.net.ServerSocket
import java.net.Socket
import java.net.SocketTimeoutException
import java.nio.charset.StandardCharsets
import java.security.MessageDigest
import java.util.Collections
import java.util.Locale
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.ExecutorService
import java.util.concurrent.RejectedExecutionException
import java.util.concurrent.SynchronousQueue
import java.util.concurrent.ThreadPoolExecutor
import java.util.concurrent.TimeUnit

/**
 * Isolated opt-in LAN / Hotspot / Tailscale CloudCode BYOK bridge server (Mode B).
 *
 * Security properties:
 * - Runs on its own ephemeral `0.0.0.0:0` (or pinned local interface) [ServerSocket] ONLY while
 *   the user explicitly enables Direct LAN Remote BYOK — never exposes `SystemGatewayServer`.
 * - Generates a fresh 32-byte (64-hex) random per-session path token on every [start] and verifies
 *   `/cloudcode/<token>/...` in constant time via [MessageDigest.isEqual].
 * - Rejects any request carrying a browser `Origin` or `Sec-Fetch-Site` header (`403`) or
 *   CORS-safelisted mutating `Content-Type` (`415`), CL+TE (`400`), >MAX_HEADERS (`431`),
 *   >MAX_BODY_BYTES (`413`), slowloris pre-auth deadline, and caps concurrent connections at 24.
 * - Delegates stripped `/cloudcode/...` requests to [CloudCodeHybridProxy.handle] with
 *   `strictOAuthPassthrough = true` so Desktop's Google OAuth token and `cloudaicompanionProject`
 *   are never overwritten by Android's local account state.
 */
class RemoteByokLanServer {

    /** Internal delegate hook for unit testing without live Google/BYOK upstreams. */
    internal fun interface RequestDelegate {
        @Throws(IOException::class)
        fun handle(
            method: String,
            strippedPath: String,
            headers: Map<String, String>,
            bodyBytes: ByteArray,
            clientSock: Socket,
            clientOut: OutputStream,
        )
    }

    /** Represents a candidate local network interface address for priority sorting. */
    internal class InterfaceCandidate(
        interfaceName: String?,
        hostAddress: String?,
    ) {
        @JvmField val interfaceName: String = interfaceName ?: ""
        @JvmField val hostAddress: String = hostAddress ?: ""
    }

    /** Result of validating and stripping a `/cloudcode/<token>/...` request target. */
    internal class PathMatchResult private constructor(
        @JvmField val ok: Boolean,
        @JvmField val rejectStatus: Int,
        @JvmField val rejectMessage: String,
        @JvmField val strippedPath: String,
    ) {
        companion object {
            @JvmStatic
            fun allowed(strippedPath: String): PathMatchResult =
                PathMatchResult(true, 200, "", strippedPath)

            @JvmStatic
            fun rejected(status: Int, message: String): PathMatchResult =
                PathMatchResult(false, status, message, "")
        }
    }

    private class PayloadTooLargeException(msg: String) : IOException(msg)

    private val appContext: Context?

    @Volatile
    private var bindAddress: InetAddress?

    @Volatile
    private var activeBindAddress: InetAddress? = null

    private val delegate: RequestDelegate?
    private val activeSockets: MutableSet<Socket> =
        Collections.newSetFromMap(ConcurrentHashMap())

    @Volatile
    private var serverSocket: ServerSocket? = null

    @Volatile
    private var acceptThread: Thread? = null

    @Volatile
    private var connExecutor: ExecutorService? = null

    @Volatile
    private var running: Boolean = false

    @Volatile
    private var boundPort: Int = 0

    @Volatile
    private var activeToken: String = ""

    @Volatile
    private var preAuthHeaderDeadlineMs: Int = DEFAULT_PREAUTH_HEADER_DEADLINE_MS

    constructor(context: Context?) {
        this.appContext = context?.applicationContext ?: context
        this.bindAddress = null // 0.0.0.0 wildcard
        this.delegate = RequestDelegate { method, strippedPath, headers, bodyBytes, clientSock, clientOut ->
            acquireWakeLeaseSafe()
            try {
                CloudCodeHybridProxy.handle(
                    appContext, method, strippedPath, headers, bodyBytes, clientSock, clientOut, true
                )
            } finally {
                releaseWakeLeaseSafe()
            }
        }
    }

    /** Internal constructor for pure-JVM unit tests. */
    internal constructor(bindAddress: InetAddress?, delegate: RequestDelegate?) {
        this.appContext = null
        this.bindAddress = bindAddress
        this.delegate = delegate
    }

    /**
     * Pins the listener to a specific local interface address (loopback for `adb reverse`,
     * or the exact Wi-Fi / Hotspot / Tailscale address the user selected) instead of binding the
     * `0.0.0.0` wildcard. Passing `null` restores wildcard binding.
     */
    @Synchronized
    fun setBindAddress(address: InetAddress?) {
        this.bindAddress = address
    }

    @Synchronized
    fun getBindAddress(): InetAddress? = this.bindAddress

    /** Internal: shortens the pre-auth header deadline for fast, deterministic tests. */
    internal fun setPreAuthHeaderDeadlineMsForTest(ms: Int) {
        this.preAuthHeaderDeadlineMs = if (ms > 0) ms else DEFAULT_PREAUTH_HEADER_DEADLINE_MS
    }

    /**
     * Starts the isolated LAN bridge listener on an ephemeral port with a freshly generated
     * 32-byte (64-hex) per-session path token. Idempotent while already running.
     */
    @Synchronized
    @Throws(IOException::class)
    fun start(): Int {
        val target = bindAddress
        val sameBind = if (target == null) {
            activeBindAddress == null
        } else {
            target == activeBindAddress
        }
        val existing = serverSocket
        if (running && boundPort > 0 && existing != null && !existing.isClosed
            && activeToken.isNotEmpty()
        ) {
            if (sameBind) {
                return boundPort
            }
            stop()
        }

        val ss = ServerSocket()
        try {
            ss.reuseAddress = true
            if (target != null) {
                ss.bind(InetSocketAddress(target, 0), 32)
            } else {
                ss.bind(InetSocketAddress(0), 32)
            }
        } catch (e: IOException) {
            try {
                ss.close()
            } catch (_: IOException) {
            }
            throw e
        }

        val sessionToken = RelayCodec.randomHex(TOKEN_BYTE_LENGTH)
        this.serverSocket = ss
        this.activeBindAddress = target
        this.boundPort = ss.localPort
        this.activeToken = sessionToken
        this.running = true

        // Bounded cached pool: threads are created on demand up to the cap and expire when idle,
        // so a pre-auth connection flood can never exceed MAX_CONCURRENT_CONNECTIONS threads.
        this.connExecutor = ThreadPoolExecutor(
            0,
            MAX_CONCURRENT_CONNECTIONS,
            30L,
            TimeUnit.SECONDS,
            SynchronousQueue(),
            RelayCodec.namedDaemonFactory("AgyRemoteByokLanConn"),
        )

        val acceptSock = ss
        this.acceptThread = Thread({ acceptLoop(acceptSock) }, "AgyRemoteByokLanAccept").apply {
            isDaemon = true
            start()
        }

        logInfo("Started isolated Remote BYOK LAN bridge on port ${this.boundPort}")
        return this.boundPort
    }

    /** Stops the LAN bridge immediately, invalidates the session token, and closes active sockets. */
    @Synchronized
    fun stop() {
        running = false
        boundPort = 0
        activeToken = ""
        activeBindAddress = null

        val ss = serverSocket
        serverSocket = null
        if (ss != null) {
            try {
                ss.close()
            } catch (_: Throwable) {
            }
        }
        val at = acceptThread
        acceptThread = null
        at?.interrupt()
        for (s in activeSockets) {
            try {
                s.close()
            } catch (_: Throwable) {
            }
        }
        activeSockets.clear()
        val exec = connExecutor
        connExecutor = null
        exec?.shutdownNow()
    }

    /**
     * Stops the server only if its currently active token matches [expectedToken].
     * Prevents a stale/cancelled worker thread from stopping a newer session's LAN listener.
     */
    @Synchronized
    internal fun stopIfTokenMatches(expectedToken: String?) {
        if (expectedToken.isNullOrEmpty()) {
            return
        }
        val cur = activeToken
        if (cur.isNotEmpty()
            && MessageDigest.isEqual(
                cur.toByteArray(StandardCharsets.UTF_8),
                expectedToken.toByteArray(StandardCharsets.UTF_8),
            )
        ) {
            stop()
        }
    }

    fun isRunning(): Boolean {
        val ss = serverSocket
        return running && boundPort > 0 && ss != null && !ss.isClosed
    }

    fun getPort(): Int = if (isRunning()) boundPort else 0

    /** Internal: NEVER expose raw token to JavaScript or user-facing logs. */
    internal fun getActiveToken(): String = if (isRunning()) activeToken else ""

    private fun acceptLoop(ss: ServerSocket) {
        while (running && !ss.isClosed) {
            try {
                val client = ss.accept()
                if (!running) {
                    closeQuietly(client)
                    break
                }
                val exec = connExecutor
                if (exec == null || exec.isShutdown) {
                    closeQuietly(client)
                    break
                }
                activeSockets.add(client)
                try {
                    exec.submit {
                        try {
                            handleClient(client)
                        } finally {
                            activeSockets.remove(client)
                        }
                    }
                } catch (_: RejectedExecutionException) {
                    // Pool is at MAX_CONCURRENT_CONNECTIONS (pre-auth flood) or was shut down by
                    // stop() between the isShutdown() check and submit(): drop this connection and
                    // keep accepting rather than leaking the socket or killing the accept loop.
                    activeSockets.remove(client)
                    closeQuietly(client)
                    if (exec.isShutdown || !running) {
                        val cur = connExecutor
                        if (cur == null || cur.isShutdown) {
                            break
                        }
                    }
                }
            } catch (e: IOException) {
                if (running) {
                    logWarn("LAN bridge accept error: ${e.message}")
                }
                break
            } catch (t: Throwable) {
                // Never let one bad accept kill the listener.
                if (running) {
                    logWarn("LAN bridge accept unexpected error: ${t.message}")
                }
            }
        }
    }

    private fun handleClient(client: Socket) {
        try {
            client.use { sock ->
                BufferedInputStream(sock.getInputStream(), CLIENT_BUFFER_BYTES).use { input ->
                    sock.getOutputStream().use { out ->
                        val deadlineMs = preAuthHeaderDeadlineMs
                        sock.soTimeout = maxOf(1, deadlineMs)
                        val headerDeadlineNanos = System.nanoTime() +
                            TimeUnit.MILLISECONDS.toNanos(deadlineMs.toLong())
                        val reqLine = readHeaderLine(sock, input, headerDeadlineNanos)
                        if (reqLine.isNullOrEmpty()) {
                            return
                        }
                        val parts = reqLine.split(" ")
                        if (parts.size < 2) {
                            writeJsonError(out, 400, "Bad Request", "Malformed HTTP request line")
                            return
                        }
                        val method = parts[0].uppercase(Locale.US)
                        val rawPath = parts[1]

                        val headers = LinkedHashMap<String, String>()
                        var contentLength = 0L
                        var sawContentLength = false
                        var sawTransferEncoding = false
                        var isChunked = false
                        var expectContinue = false
                        var sawForbiddenBrowserHeader = false
                        var sawForbiddenCorsContentType = false
                        val isMutatingMethod = method == "POST" || method == "PUT" || method == "PATCH"
                        var headerCount = 0
                        var line: String?
                        while (readHeaderLine(sock, input, headerDeadlineNanos).also { line = it } != null
                            && line!!.isNotEmpty()
                        ) {
                            headerCount++
                            if (headerCount > MAX_HEADERS) {
                                writeJsonError(out, 431, "Request Header Fields Too Large", "Too many headers")
                                return
                            }
                            val cur = line
                            val colonIdx = cur.indexOf(':')
                            if (colonIdx <= 0) {
                                continue
                            }
                            val hName = cur.substring(0, colonIdx).trim()
                            val hVal = cur.substring(colonIdx + 1).trim()
                            if (hName.isEmpty()) {
                                continue
                            }
                            val lowerName = hName.lowercase(Locale.US)
                            if (lowerName == "origin" || lowerName == "sec-fetch-site") {
                                sawForbiddenBrowserHeader = true
                            } else if (lowerName == "content-type" && isMutatingMethod
                                && isCorsSafelistedMediaType(hVal)
                            ) {
                                sawForbiddenCorsContentType = true
                            }
                            headers[hName] = hVal
                            if (lowerName == "content-length") {
                                val parsedCl = try {
                                    hVal.toLong()
                                } catch (_: NumberFormatException) {
                                    writeJsonError(out, 400, "Bad Request", "Invalid Content-Length")
                                    return
                                }
                                if (sawContentLength && parsedCl != contentLength) {
                                    writeJsonError(out, 400, "Bad Request", "Conflicting Content-Length headers")
                                    return
                                }
                                sawContentLength = true
                                contentLength = parsedCl
                            } else if (lowerName == "transfer-encoding") {
                                sawTransferEncoding = true
                                if (hVal.lowercase(Locale.US).contains("chunked")) {
                                    isChunked = true
                                }
                            } else if (lowerName == "expect"
                                && hVal.lowercase(Locale.US).contains("100-continue")
                            ) {
                                expectContinue = true
                            }
                        }

                        // 1. Browser CSRF / cross-origin protection (immune to duplicate/empty header overwrite)
                        if (sawForbiddenBrowserHeader || hasForbiddenBrowserHeaders(headers)) {
                            writeJsonError(
                                out, 403, "Forbidden",
                                "Browser Origin and Sec-Fetch-Site headers are not permitted",
                            )
                            return
                        }

                        // 1b. Request smuggling (RFC 9112 §6.3): Content-Length + Transfer-Encoding is ambiguous
                        if (sawTransferEncoding && sawContentLength) {
                            writeJsonError(
                                out, 400, "Bad Request",
                                "Content-Length and Transfer-Encoding must not be combined",
                            )
                            return
                        }

                        // 2. Path & per-session constant-time token check
                        val match = validateAndStripTokenPath(rawPath, activeToken)
                        if (!match.ok) {
                            writeJsonError(
                                out,
                                match.rejectStatus,
                                if (match.rejectStatus == 404) "Not Found" else "Forbidden",
                                match.rejectMessage,
                            )
                            return
                        }

                        // 3. Reject CORS-safelisted form/text content-types on mutating requests (immune to duplicates)
                        if (sawForbiddenCorsContentType || isForbiddenCorsContentType(method, headers)) {
                            writeJsonError(out, 415, "Unsupported Media Type", "Use application/json")
                            return
                        }

                        if (contentLength < 0L) {
                            writeJsonError(out, 400, "Bad Request", "Negative Content-Length")
                            return
                        }
                        if (contentLength > MAX_BODY_BYTES) {
                            writeJsonError(out, 413, "Payload Too Large", "Request body exceeds maximum size")
                            return
                        }

                        if (expectContinue) {
                            out.write("HTTP/1.1 100 Continue\r\n\r\n".toByteArray(StandardCharsets.US_ASCII))
                            out.flush()
                        }

                        sock.soTimeout = BODY_READ_TIMEOUT_MS
                        val bodyBytes = try {
                            readRequestBodyBytes(input, contentLength.toInt(), isChunked)
                        } catch (ptl: PayloadTooLargeException) {
                            writeJsonError(out, 413, "Payload Too Large", ptl.message)
                            return
                        } catch (_: IOException) {
                            writeJsonError(out, 400, "Bad Request", "Failed to read request body")
                            return
                        }

                        delegate?.handle(method, match.strippedPath, headers, bodyBytes, sock, out)
                    }
                }
            }
        } catch (_: SocketTimeoutException) {
            // Pre-auth header deadline exceeded: drop the connection silently.
            logWarn("LAN bridge dropped slow/incomplete client before authentication")
        } catch (t: Throwable) {
            logWarn("LAN bridge client error: ${t.message}")
        }
    }

    companion object {
        private const val TAG = "RemoteByokLanServer"
        private const val TOKEN_BYTE_LENGTH = 32
        private const val BODY_READ_TIMEOUT_MS = 180_000
        internal const val DEFAULT_PREAUTH_HEADER_DEADLINE_MS: Int = 15_000
        private const val MAX_HEADER_LINE_BYTES = 16 * 1024
        private const val MAX_HEADERS = 128
        internal const val MAX_BODY_BYTES: Int = 64 * 1024 * 1024
        internal const val MAX_CONCURRENT_CONNECTIONS: Int = 24
        private const val CLIENT_BUFFER_BYTES = 8192

        /**
         * Resolves [selectedHost] to a local [InetAddress] when it refers to loopback
         * (`127.0.0.0/8`, `::1`, `localhost`) or an IP literal currently assigned to
         * an active local network interface (such as Tailscale `100.64.0.0/10` or Wi-Fi LAN).
         * Returns `null` (meaning `0.0.0.0` wildcard fallback) for non-local hostnames or
         * external/NAT addresses that cannot be bound locally.
         */
        @JvmStatic
        fun resolveLocalBindAddress(selectedHost: String?): InetAddress? {
            val clean = sanitizeLanHostOverride(selectedHost)
            if (clean.isNullOrEmpty()) {
                return null
            }
            try {
                if ("localhost".equals(clean, ignoreCase = true)) {
                    return InetAddress.getLoopbackAddress()
                }
                if (isValidIpv4(clean)) {
                    val octets = parseIpv4Octets(clean)
                    if (octets != null && octets[0] == 127) {
                        return InetAddress.getByName(clean)
                    }
                    return findLocalInterfaceAddress(clean)
                }
                if (isValidIpv6Literal(clean)) {
                    val parsed = InetAddress.getByName(clean)
                    if (parsed.isLoopbackAddress) {
                        return parsed
                    }
                    return findLocalInterfaceAddress(parsed.hostAddress)
                }
            } catch (_: Throwable) {
            }
            // Non-local hostname -> fall back to 0.0.0.0 wildcard
            return null
        }

        private fun findLocalInterfaceAddress(canonicalIp: String?): InetAddress? {
            if (canonicalIp.isNullOrEmpty()) {
                return null
            }
            try {
                val ifaces = NetworkInterface.getNetworkInterfaces()
                while (ifaces != null && ifaces.hasMoreElements()) {
                    val nif = ifaces.nextElement() ?: continue
                    val isUp = try {
                        nif.isUp
                    } catch (_: Throwable) {
                        false
                    }
                    if (!isUp) continue
                    val addrs = nif.inetAddresses
                    while (addrs != null && addrs.hasMoreElements()) {
                        val addr = addrs.nextElement() ?: continue
                        var host = addr.hostAddress ?: continue
                        val pct = host.indexOf('%')
                        if (pct >= 0) {
                            host = host.substring(0, pct)
                        }
                        if (canonicalIp.equals(host, ignoreCase = true)) {
                            return addr
                        }
                    }
                }
            } catch (_: Throwable) {
            }
            return null
        }

        /** Builds the real Desktop `SetCloudCodeURL` value containing the per-session token. */
        @JvmStatic
        fun buildActualCloudCodeUrl(host: String?, port: Int, token: String?): String {
            val formattedHost = formatHostForUrl(host)
            if (formattedHost.isEmpty() || port <= 0 || port > 65535 || token.isNullOrEmpty()) {
                return ""
            }
            return "http://$formattedHost:$port/cloudcode/$token"
        }

        /** Builds the UI-safe redacted URL shown in `getRemoteByokState`. */
        @JvmStatic
        fun buildRedactedCloudCodeUrl(host: String?, port: Int): String {
            val formattedHost = formatHostForUrl(host)
            if (formattedHost.isEmpty() || port <= 0 || port > 65535) {
                return ""
            }
            return "http://$formattedHost:$port/cloudcode/<token>"
        }

        /**
         * Trims and validates a user-supplied LAN host override (IPv4, IPv6, or RFC 1123 hostname).
         * Rejects whitespace, control characters, URL schemes/paths/userinfo/ports, or invalid syntax
         * by returning `null`. Returns `""` when input is null or blank.
         */
        @JvmStatic
        fun sanitizeLanHostOverride(raw: String?): String? {
            if (raw == null) {
                return ""
            }
            val trimmed = raw.trim()
            if (trimmed.isEmpty()) {
                return ""
            }
            for (i in 0 until trimmed.length) {
                val c = trimmed[i]
                if (c.code <= 0x20 || c.code >= 0x7F) {
                    return null
                }
                if (c == '/' || c == '\\' || c == '?' || c == '#' || c == '@'
                    || c == '%' || c == '"' || c == '\'' || c == '<' || c == '>'
                    || c == ';' || c == ','
                ) {
                    return null
                }
            }
            // Unwrap bracketed IPv6 literal if provided
            if (trimmed.startsWith("[") || trimmed.endsWith("]")) {
                if (!trimmed.startsWith("[") || !trimmed.endsWith("]") || trimmed.length < 4) {
                    return null
                }
                val inner = trimmed.substring(1, trimmed.length - 1)
                return if (isValidIpv6Literal(inner)) inner else null
            }
            if (isValidIpv4(trimmed)) {
                return trimmed
            }
            if (trimmed.indexOf(':') >= 0) {
                return if (isValidIpv6Literal(trimmed)) trimmed else null
            }
            if (isValidHostname(trimmed)) {
                return trimmed
            }
            return null
        }

        @JvmStatic
        fun isValidLanHost(raw: String?): Boolean {
            if (raw == null || raw.trim().isEmpty()) {
                return false
            }
            val sanitized = sanitizeLanHostOverride(raw)
            return !sanitized.isNullOrEmpty()
        }

        @JvmStatic
        internal fun formatHostForUrl(host: String?): String {
            val clean = sanitizeLanHostOverride(host)
            if (clean.isNullOrEmpty()) {
                return ""
            }
            return if (clean.indexOf(':') >= 0) "[$clean]" else clean
        }

        @JvmStatic
        internal fun isValidIpv4(s: String?): Boolean {
            if (s.isNullOrEmpty() || s.length > 15) {
                return false
            }
            val parts = s.split(".")
            if (parts.size != 4) {
                return false
            }
            for (p in parts) {
                if (p.isEmpty() || p.length > 3) {
                    return false
                }
                if (p.length > 1 && p[0] == '0') {
                    return false
                }
                var value = 0
                for (i in 0 until p.length) {
                    val c = p[i]
                    if (c < '0' || c > '9') {
                        return false
                    }
                    value = value * 10 + (c - '0')
                }
                if (value < 0 || value > 255) {
                    return false
                }
            }
            return true
        }

        @JvmStatic
        internal fun isValidIpv6Literal(s: String?): Boolean {
            if (s == null || s.length < 2 || s.length > 45) {
                return false
            }
            var colonCount = 0
            for (i in 0 until s.length) {
                val c = s[i]
                val hex = (c in '0'..'9') || (c in 'a'..'f') || (c in 'A'..'F')
                if (c == ':') {
                    colonCount++
                } else if (!hex && c != '.') {
                    return false
                }
            }
            if (colonCount < 2) {
                return false
            }
            if (s.contains(":::")) {
                return false
            }
            val firstCompress = s.indexOf("::")
            if (firstCompress >= 0 && s.indexOf("::", firstCompress + 2) >= 0) {
                return false
            }
            if ((s.startsWith(":") && !s.startsWith("::"))
                || (s.endsWith(":") && !s.endsWith("::"))
            ) {
                return false
            }
            val halves = if (firstCompress >= 0) {
                arrayOf(s.substring(0, firstCompress), s.substring(firstCompress + 2))
            } else {
                arrayOf(s)
            }
            var groupCount = 0
            for (h in halves.indices) {
                val half = halves[h]
                if (half.isEmpty()) {
                    continue
                }
                val groups = half.split(":")
                for (g in groups.indices) {
                    val grp = groups[g]
                    if (grp.isEmpty()) {
                        return false
                    }
                    val isLastOverall = (h == halves.size - 1) && (g == groups.size - 1)
                    if (grp.indexOf('.') >= 0) {
                        if (!isLastOverall || !isValidIpv4(grp)) {
                            return false
                        }
                        groupCount += 2
                    } else {
                        if (grp.length > 4) {
                            return false
                        }
                        for (i in 0 until grp.length) {
                            val c = grp[i]
                            val hex = (c in '0'..'9') || (c in 'a'..'f') || (c in 'A'..'F')
                            if (!hex) {
                                return false
                            }
                        }
                        groupCount += 1
                    }
                }
            }
            return if (firstCompress >= 0) groupCount < 8 else groupCount == 8
        }

        @JvmStatic
        internal fun isValidHostname(s: String?): Boolean {
            if (s.isNullOrEmpty() || s.length > 253) {
                return false
            }
            if (s.startsWith(".") || s.endsWith(".")) {
                return false
            }
            val labels = s.split(".")
            var allNumeric = true
            for (label in labels) {
                if (label.isEmpty() || label.length > 63) {
                    return false
                }
                if (label[0] == '-' || label[label.length - 1] == '-') {
                    return false
                }
                for (i in 0 until label.length) {
                    val c = label[i]
                    val alpha = (c in 'a'..'z') || (c in 'A'..'Z')
                    val digit = c in '0'..'9'
                    if (!alpha && !digit && c != '-') {
                        return false
                    }
                    if (!digit) {
                        allNumeric = false
                    }
                }
            }
            // Pure dotted-numeric strings must have matched isValidIpv4 above
            return !allNumeric
        }

        /**
         * Enumerates active non-loopback IPv4 addresses on this device, prioritized for Desktop
         * reachability: Tailscale/CGNAT (`100.64.0.0/10` on VPN/tun), Wi-Fi/Hotspot
         * (`wlan*`/`ap*`/`swlan*`), USB/Ethernet, and other RFC1918 interfaces.
         * Excludes cellular carrier interfaces (`rmnet*`, `ccmni*`, `clat*`, etc.).
         */
        @JvmStatic
        fun detectReachableLanIps(): List<String> {
            val candidates = ArrayList<InterfaceCandidate>()
            try {
                val ifaces = NetworkInterface.getNetworkInterfaces()
                while (ifaces != null && ifaces.hasMoreElements()) {
                    val nif = ifaces.nextElement() ?: continue
                    val usable = try {
                        nif.isUp && !nif.isLoopback
                    } catch (_: Throwable) {
                        false
                    }
                    if (!usable) continue
                    val ifName = nif.name ?: ""
                    val addrs = nif.inetAddresses
                    while (addrs != null && addrs.hasMoreElements()) {
                        val addr = addrs.nextElement()
                        if (addr !is Inet4Address) {
                            continue
                        }
                        if (addr.isLoopbackAddress || addr.isLinkLocalAddress
                            || addr.isAnyLocalAddress || addr.isMulticastAddress
                        ) {
                            continue
                        }
                        val host = addr.hostAddress
                        if (host != null && isValidIpv4(host)) {
                            candidates.add(InterfaceCandidate(ifName, host))
                        }
                    }
                }
            } catch (_: Throwable) {
            }
            return prioritizeLanCandidates(candidates)
        }

        /** Pure priority sorter for LAN IPv4 candidates (unit-testable without live NICs). */
        @JvmStatic
        internal fun prioritizeLanCandidates(candidates: List<InterfaceCandidate>?): List<String> {
            if (candidates.isNullOrEmpty()) {
                return emptyList()
            }
            val filtered = ArrayList<InterfaceCandidate>()
            for (c in candidates) {
                if (!isValidIpv4(c.hostAddress)) {
                    continue
                }
                if (isExcludedInterfaceName(c.interfaceName)) {
                    continue
                }
                if (isLoopbackOrLinkLocalIpv4(c.hostAddress)) {
                    continue
                }
                filtered.add(c)
            }
            filtered.sortWith { a, b ->
                val sa = scoreCandidate(a)
                val sb = scoreCandidate(b)
                if (sa != sb) sa.compareTo(sb) else a.hostAddress.compareTo(b.hostAddress)
            }
            val dedup = LinkedHashSet<String>()
            for (c in filtered) {
                dedup.add(c.hostAddress)
            }
            return ArrayList(dedup)
        }

        private fun isExcludedInterfaceName(rawName: String?): Boolean {
            if (rawName == null) {
                return false
            }
            val n = rawName.trim().lowercase(Locale.US)
            return n.startsWith("lo")
                || n.startsWith("rmnet")
                || n.startsWith("v4-rmnet")
                || n.startsWith("r_rmnet")
                || n.startsWith("ccmni")
                || n.startsWith("clat")
                || n.startsWith("pdp")
                || n.startsWith("wwan")
                || n.startsWith("dummy")
                || n.startsWith("sit")
                || n.startsWith("ip6tnl")
        }

        private fun scoreCandidate(c: InterfaceCandidate): Int {
            val iface = c.interfaceName.trim().lowercase(Locale.US)
            val ip = c.hostAddress
            val cgnat = isCgnat100Ipv4(ip)
            val rfc1918 = isRfc1918Ipv4(ip)
            val isVpn = iface.startsWith("tailscale") || iface.startsWith("tun")
                || iface.startsWith("utun") || iface.startsWith("wg")
            val isWifi = iface.startsWith("wlan") || iface.startsWith("ap")
                || iface.startsWith("swlan") || iface.startsWith("softap")
                || iface.startsWith("wifi") || iface.startsWith("wl")
            val isWiredOrUsb = iface.startsWith("eth") || iface.startsWith("en")
                || iface.startsWith("rndis") || iface.startsWith("usb") || iface.startsWith("ncm")

            if (cgnat && isVpn) return 10
            if (cgnat) return 15
            if (isWifi && rfc1918) return 20
            if (isWiredOrUsb && rfc1918) return 25
            if (isVpn && rfc1918) return 28
            if (rfc1918) return 35
            if (isWifi) return 40
            if (isWiredOrUsb) return 45
            return 60
        }

        @JvmStatic
        internal fun isCgnat100Ipv4(ip: String?): Boolean {
            val o = parseIpv4Octets(ip)
            return o != null && o[0] == 100 && o[1] in 64..127
        }

        @JvmStatic
        internal fun isRfc1918Ipv4(ip: String?): Boolean {
            val o = parseIpv4Octets(ip) ?: return false
            if (o[0] == 192 && o[1] == 168) return true
            if (o[0] == 10) return true
            return o[0] == 172 && o[1] in 16..31
        }

        private fun isLoopbackOrLinkLocalIpv4(ip: String?): Boolean {
            val o = parseIpv4Octets(ip) ?: return true
            if (o[0] == 127 || o[0] == 0) return true
            return o[0] == 169 && o[1] == 254
        }

        private fun parseIpv4Octets(ip: String?): IntArray? {
            if (ip == null || !isValidIpv4(ip)) return null
            val parts = ip.split(".")
            return intArrayOf(
                parts[0].toInt(),
                parts[1].toInt(),
                parts[2].toInt(),
                parts[3].toInt(),
            )
        }

        /** Constant-time token verification backed by [MessageDigest.isEqual]. */
        @JvmStatic
        internal fun constantTimeTokenEquals(expected: String?, provided: String?): Boolean {
            if (expected.isNullOrEmpty() || provided.isNullOrEmpty()) {
                return false
            }
            val a = expected.toByteArray(StandardCharsets.UTF_8)
            val b = provided.toByteArray(StandardCharsets.UTF_8)
            return MessageDigest.isEqual(a, b)
        }

        /**
         * Validates an incoming request target against the active per-session path token and strips
         * `/<token>` to produce the canonical `/cloudcode/...` path for [CloudCodeHybridProxy].
         */
        @JvmStatic
        internal fun validateAndStripTokenPath(rawRequestTarget: String?, expectedToken: String?): PathMatchResult {
            if (rawRequestTarget.isNullOrEmpty()) {
                return PathMatchResult.rejected(404, "Not found")
            }
            var pathPart = rawRequestTarget
            var queryPart = ""
            val qIdx = rawRequestTarget.indexOf('?')
            if (qIdx >= 0) {
                pathPart = rawRequestTarget.substring(0, qIdx)
                queryPart = rawRequestTarget.substring(qIdx)
            }

            if ("/cloudcode" == pathPart) {
                return PathMatchResult.rejected(403, "Forbidden: missing bridge token")
            }
            if (!pathPart.startsWith("/cloudcode/")) {
                return PathMatchResult.rejected(404, "Not found")
            }

            val afterPrefix = pathPart.substring("/cloudcode/".length)
            val nextSlash = afterPrefix.indexOf('/')
            val providedToken = if (nextSlash >= 0) afterPrefix.substring(0, nextSlash) else afterPrefix
            var remainder = if (nextSlash >= 0) afterPrefix.substring(nextSlash) else "/"
            if (remainder.isEmpty()) {
                remainder = "/"
            }

            if (!constantTimeTokenEquals(expectedToken, providedToken)) {
                return PathMatchResult.rejected(403, "Forbidden: invalid bridge token")
            }

            val stripped = "/cloudcode$remainder$queryPart"
            return PathMatchResult.allowed(stripped)
        }

        /** Rejects browser cross-origin / fetch-metadata requests (key presence, even if empty). */
        @JvmStatic
        internal fun hasForbiddenBrowserHeaders(headers: Map<String, String>?): Boolean {
            if (headers.isNullOrEmpty()) {
                return false
            }
            for ((k, _) in headers) {
                val kl = k.trim().lowercase(Locale.US)
                if (kl == "origin" || kl == "sec-fetch-site") {
                    return true
                }
            }
            return false
        }

        @JvmStatic
        internal fun isCorsSafelistedMediaType(contentTypeValue: String?): Boolean {
            if (contentTypeValue == null) {
                return false
            }
            val semi = contentTypeValue.indexOf(';')
            val media = (if (semi >= 0) contentTypeValue.substring(0, semi) else contentTypeValue)
                .trim().lowercase(Locale.US)
            return media == "text/plain"
                || media == "application/x-www-form-urlencoded"
                || media == "multipart/form-data"
        }

        @JvmStatic
        internal fun isForbiddenCorsContentType(method: String?, headers: Map<String, String>?): Boolean {
            if (headers.isNullOrEmpty()) {
                return false
            }
            val m = method?.uppercase(Locale.US) ?: ""
            if (m != "POST" && m != "PUT" && m != "PATCH") {
                return false
            }
            for ((k, v) in headers) {
                if ("content-type".equals(k.trim(), ignoreCase = true)) {
                    if (isCorsSafelistedMediaType(v)) {
                        return true
                    }
                }
            }
            return false
        }

        private fun closeQuietly(client: Socket?) {
            if (client == null) return
            try {
                client.close()
            } catch (_: Throwable) {
            }
        }

        @Throws(IOException::class)
        private fun readHeaderLine(inStream: InputStream): String? =
            readHeaderLine(null, inStream, Long.MAX_VALUE)

        /**
         * Reads one CRLF/LF-terminated line. When [deadlineNanos] is finite, updates the socket's
         * `SO_TIMEOUT` to the remaining wall-clock budget before any blocking network read and
         * throws [SocketTimeoutException] once the deadline passes, defeating byte-by-byte
         * slowloris clients.
         */
        @Throws(IOException::class)
        private fun readHeaderLine(sock: Socket?, inStream: InputStream, deadlineNanos: Long): String? {
            val baos = ByteArrayOutputStream(128)
            var b: Int
            var prev = -1
            while (true) {
                if (deadlineNanos != Long.MAX_VALUE) {
                    val remainingNanos = deadlineNanos - System.nanoTime()
                    if (remainingNanos <= 0L) {
                        throw SocketTimeoutException("Absolute header deadline exceeded")
                    }
                    if (sock != null && inStream.available() == 0) {
                        val remainingMs = minOf(
                            Int.MAX_VALUE.toLong(),
                            maxOf(1L, (remainingNanos + 999_999L) / 1_000_000L),
                        ).toInt()
                        sock.soTimeout = remainingMs
                    }
                }
                b = inStream.read()
                if (b == -1) {
                    break
                }
                if (b == '\n'.code) {
                    val arr = baos.toByteArray()
                    var len = arr.size
                    if (len > 0 && prev == '\r'.code) {
                        len--
                    }
                    return String(arr, 0, len, StandardCharsets.ISO_8859_1)
                }
                if (baos.size() >= MAX_HEADER_LINE_BYTES) {
                    throw IOException("Header line too long")
                }
                baos.write(b)
                prev = b
            }
            if (baos.size() == 0) {
                return null
            }
            return String(baos.toByteArray(), StandardCharsets.ISO_8859_1)
        }

        @Throws(IOException::class)
        private fun readRequestBodyBytes(inStream: InputStream, contentLength: Int, isChunked: Boolean): ByteArray {
            if (isChunked) {
                val baos = ByteArrayOutputStream()
                val buf = ByteArray(8192)
                var total = 0L
                while (true) {
                    val sizeLine = readHeaderLine(inStream)
                        ?: throw IOException("Unexpected EOF in chunk size")
                    val semi = sizeLine.indexOf(';')
                    val hex = (if (semi >= 0) sizeLine.substring(0, semi) else sizeLine).trim()
                    if (hex.isEmpty()) {
                        throw IOException("Empty chunk size")
                    }
                    val chunkSizeLong = try {
                        hex.toLong(16)
                    } catch (_: NumberFormatException) {
                        throw IOException("Invalid chunk size: $hex")
                    }
                    if (chunkSizeLong < 0L) {
                        throw IOException("Negative chunk size")
                    }
                    if (chunkSizeLong == 0L) {
                        // Consume optional trailer lines until blank line (bounded like headers)
                        var trailer: String?
                        var trailerCount = 0
                        while (readHeaderLine(inStream).also { trailer = it } != null && trailer!!.isNotEmpty()) {
                            trailerCount++
                            if (trailerCount > MAX_HEADERS) {
                                throw IOException("Too many chunked trailer fields")
                            }
                        }
                        break
                    }
                    // Comparison form that cannot overflow: MAX_BODY_BYTES - total is always >= 0 here
                    if (chunkSizeLong > MAX_BODY_BYTES.toLong() - total) {
                        throw PayloadTooLargeException("Chunked payload exceeds maximum size")
                    }
                    val chunkSize = chunkSizeLong.toInt()
                    var remaining = chunkSize
                    while (remaining > 0) {
                        val r = inStream.read(buf, 0, minOf(buf.size, remaining))
                        if (r == -1) {
                            throw IOException("Unexpected EOF in chunked body")
                        }
                        baos.write(buf, 0, r)
                        remaining -= r
                    }
                    total += chunkSizeLong
                    // Consume CRLF after chunk payload
                    readHeaderLine(inStream)
                }
                return baos.toByteArray()
            }
            if (contentLength <= 0) {
                return ByteArray(0)
            }
            if (contentLength > MAX_BODY_BYTES) {
                throw PayloadTooLargeException("Payload too large: $contentLength")
            }
            val payload = ByteArray(contentLength)
            var read = 0
            while (read < contentLength) {
                val r = inStream.read(payload, read, contentLength - read)
                if (r == -1) {
                    throw IOException("Unexpected EOF reading request body")
                }
                read += r
            }
            return payload
        }

        @Throws(IOException::class)
        private fun writeJsonError(out: OutputStream, status: Int, reason: String, message: String?) {
            val escaped = message?.replace("\\", "\\\\")?.replace("\"", "\\\"") ?: "Error"
            val json = "{\"error\":{\"code\":$status,\"message\":\"$escaped\"}}"
            val body = json.toByteArray(StandardCharsets.UTF_8)
            val hdr = "HTTP/1.1 $status $reason\r\n" +
                "Content-Type: application/json; charset=utf-8\r\n" +
                "Content-Length: ${body.size}\r\n" +
                "Cache-Control: no-store\r\n" +
                "Connection: close\r\n\r\n"
            out.write(hdr.toByteArray(StandardCharsets.US_ASCII))
            out.write(body)
            out.flush()
        }

        private fun acquireWakeLeaseSafe() {
            try {
                CoreServerService.acquireWakeLease(
                    WakeLockHolder.LEASE_AI_STREAM,
                    WakeLockHolder.STREAM_LEASE_TIMEOUT_MS,
                )
            } catch (_: Throwable) {
            }
        }

        private fun releaseWakeLeaseSafe() {
            try {
                CoreServerService.releaseWakeLease(WakeLockHolder.LEASE_AI_STREAM)
            } catch (_: Throwable) {
            }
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
    }
}

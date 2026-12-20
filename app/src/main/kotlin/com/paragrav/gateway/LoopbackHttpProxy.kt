package com.paragrav.gateway

import com.paragrav.net.TcpKeepAlive
import java.io.IOException
import java.io.InputStream
import java.io.OutputStream
import java.net.Inet6Address
import java.net.InetAddress
import java.net.InetSocketAddress
import java.net.Socket
import java.nio.charset.StandardCharsets
import java.util.Collections
import java.util.Locale
import java.util.concurrent.Callable
import java.util.concurrent.CountDownLatch
import java.util.concurrent.ExecutorService
import java.util.concurrent.Future
import java.util.concurrent.TimeUnit
import java.util.concurrent.TimeoutException
import java.util.concurrent.atomic.AtomicBoolean

/**
 * Pure-JVM loopback HTTP forward and `CONNECT` tunnel proxy using Android's
 * native [InetAddress.getAllByName] DNS resolver.
 *
 * Deliberately free of `android.*` imports so JVM unit tests run directly
 * without the Android runtime.
 */
object LoopbackHttpProxy {

    private const val CONNECT_TIMEOUT_MS = 15_000
    private const val HTTP_READ_TIMEOUT_MS = 30_000
    private const val RELAY_BUFFER_SIZE = 16_384
    private val ACTIVITY_NOTIFY_INTERVAL_NANOS = TimeUnit.SECONDS.toNanos(5L)

    private val RESP_200_ESTABLISHED =
        "HTTP/1.1 200 Connection Established\r\n\r\n".toByteArray(StandardCharsets.US_ASCII)
    private val RESP_400_BAD_REQUEST =
        "HTTP/1.1 400 Bad Request\r\nConnection: close\r\n\r\n".toByteArray(StandardCharsets.US_ASCII)
    private val RESP_403_FORBIDDEN =
        "HTTP/1.1 403 Forbidden\r\nConnection: close\r\n\r\n".toByteArray(StandardCharsets.US_ASCII)
    private val RESP_502_BAD_GATEWAY =
        "HTTP/1.1 502 Bad Gateway\r\nConnection: close\r\n\r\n".toByteArray(StandardCharsets.US_ASCII)

    private val HOP_BY_HOP_HEADERS: Set<String> = Collections.unmodifiableSet(
        hashSetOf(
            "connection",
            "keep-alive",
            "proxy-authenticate",
            "proxy-authorization",
            "proxy-connection",
            "te",
            "trailer",
            "transfer-encoding",
            "upgrade",
        ),
    )

    private class ParsedTarget(
        val host: String,
        val port: Int,
        val originTarget: String?,
    )

    class ForbiddenTargetException(message: String) : IOException(message)

    /** Testable socket connection hook used by [connectUpstream]. */
    fun interface SocketConnector {
        @Throws(IOException::class)
        fun connect(addr: InetAddress, port: Int, connectTimeoutMs: Int, readTimeoutMs: Int): Socket?
    }

    private val DEFAULT_SOCKET_CONNECTOR = SocketConnector { addr, port, connectTimeoutMs, readTimeoutMs ->
        val sock = Socket()
        try {
            sock.connect(InetSocketAddress(addr, port), connectTimeoutMs)
            if (readTimeoutMs > 0) {
                sock.soTimeout = readTimeoutMs
            }
            sock
        } catch (e: IOException) {
            closeQuietly(sock)
            throw e
        } catch (e: RuntimeException) {
            closeQuietly(sock)
            throw IOException("upstream connect failed: ${e.message}", e)
        }
    }

    /**
     * Handles an HTTP `CONNECT host:port` tunnel request.
     * Production traffic always blocks loopback, unspecified, link-local, and private IP targets.
     */
    @JvmStatic
    fun handleConnect(
        target: String?,
        headers: Map<String, String>?,
        clientSocket: Socket?,
        clientIn: InputStream?,
        clientOut: OutputStream?,
        selfGatewayPort: Int,
        executor: ExecutorService?,
    ) {
        handleConnect(target, headers, clientSocket, clientIn, clientOut, selfGatewayPort, executor, false, null)
    }

    /**
     * Handles an HTTP `CONNECT host:port` tunnel request with an optional
     * throttled callback invoked whenever tunnel payload bytes actively flow.
     */
    @JvmStatic
    fun handleConnect(
        target: String?,
        headers: Map<String, String>?,
        clientSocket: Socket?,
        clientIn: InputStream?,
        clientOut: OutputStream?,
        selfGatewayPort: Int,
        executor: ExecutorService?,
        onTrafficActivity: Runnable?,
    ) {
        handleConnect(
            target,
            headers,
            clientSocket,
            clientIn,
            clientOut,
            selfGatewayPort,
            executor,
            false,
            onTrafficActivity,
        )
    }

    /** Overload allowing loopback targets strictly in unit tests. */
    @JvmStatic
    fun handleConnect(
        target: String?,
        headers: Map<String, String>?,
        clientSocket: Socket?,
        clientIn: InputStream?,
        clientOut: OutputStream?,
        selfGatewayPort: Int,
        executor: ExecutorService?,
        allowPrivateTargetsForTest: Boolean,
    ) {
        handleConnect(
            target,
            headers,
            clientSocket,
            clientIn,
            clientOut,
            selfGatewayPort,
            executor,
            allowPrivateTargetsForTest,
            null,
        )
    }

    @JvmStatic
    fun handleConnect(
        target: String?,
        headers: Map<String, String>?,
        clientSocket: Socket?,
        clientIn: InputStream?,
        clientOut: OutputStream?,
        selfGatewayPort: Int,
        executor: ExecutorService?,
        allowPrivateTargetsForTest: Boolean,
        onTrafficActivity: Runnable?,
    ) {
        val parsed = parseConnectTarget(target)
        if (parsed == null) {
            writeBytesQuietly(clientOut, RESP_400_BAD_REQUEST)
            return
        }
        if (isSelfLoop(parsed.host, parsed.port, selfGatewayPort)) {
            writeBytesQuietly(clientOut, RESP_403_FORBIDDEN)
            return
        }
        if (!allowPrivateTargetsForTest && isBlockedHostname(parsed.host)) {
            writeBytesQuietly(clientOut, RESP_403_FORBIDDEN)
            return
        }

        val resolvedAddrs: Array<InetAddress> = try {
            resolveAndValidateTargets(parsed.host, allowPrivateTargetsForTest)
        } catch (_: ForbiddenTargetException) {
            writeBytesQuietly(clientOut, RESP_403_FORBIDDEN)
            return
        } catch (_: IOException) {
            writeBytesQuietly(clientOut, RESP_502_BAD_GATEWAY)
            return
        }

        var upstream: Socket? = null
        try {
            upstream = connectUpstream(resolvedAddrs, parsed.port, 0, allowPrivateTargetsForTest)
        } catch (_: ForbiddenTargetException) {
            closeQuietly(upstream)
            writeBytesQuietly(clientOut, RESP_403_FORBIDDEN)
            return
        } catch (_: IOException) {
            closeQuietly(upstream)
            writeBytesQuietly(clientOut, RESP_502_BAD_GATEWAY)
            return
        }

        var established = false
        val startGate = CountDownLatch(1)
        val startAborted = AtomicBoolean(false)
        val ranInline = AtomicBoolean(false)
        val callerThread = Thread.currentThread()
        try {
            if (clientOut == null || clientIn == null) {
                return
            }
            configureTunnelSockets(clientSocket, upstream)

            val finalUpstream = upstream
            val upstreamIn = upstream.getInputStream()
            val upstreamOut = upstream.getOutputStream()

            var clientToUpstreamFuture: Future<*>? = null
            var fallbackThread: Thread? = null
            val c2uTask = Runnable {
                if (Thread.currentThread() === callerThread) {
                    // A bidirectional CONNECT tunnel requires a distinct thread for client->upstream;
                    // running inline (direct executor / CallerRunsPolicy) before 200 would deadlock.
                    ranInline.set(true)
                    return@Runnable
                }
                try {
                    startGate.await()
                } catch (_: InterruptedException) {
                    Thread.currentThread().interrupt()
                    return@Runnable
                }
                if (startAborted.get()) {
                    return@Runnable
                }
                pumpStream(clientIn, upstreamOut, finalUpstream, clientSocket, onTrafficActivity)
            }

            if (executor != null) {
                try {
                    clientToUpstreamFuture = executor.submit(
                        Callable<Void?> {
                            c2uTask.run()
                            null
                        },
                    )
                } catch (_: RuntimeException) {
                    writeBytesQuietly(clientOut, RESP_502_BAD_GATEWAY)
                    return
                }
                if (ranInline.get()) {
                    writeBytesQuietly(clientOut, RESP_502_BAD_GATEWAY)
                    return
                }
            } else {
                fallbackThread = Thread(c2uTask, "LoopbackHttpProxy-C2U").apply {
                    isDaemon = true
                    start()
                }
            }

            established = true
            clientOut.write(RESP_200_ESTABLISHED)
            clientOut.flush()
            startGate.countDown()

            // Pump upstream -> client on current thread.
            pumpStream(upstreamIn, clientOut, clientSocket, finalUpstream, onTrafficActivity)

            // Wait (bounded) for client -> upstream direction before closing sockets in finally.
            // A non-FINing peer after half-close must not leak a worker + pump thread indefinitely.
            if (clientToUpstreamFuture != null) {
                try {
                    clientToUpstreamFuture.get(5L, TimeUnit.SECONDS)
                } catch (_: TimeoutException) {
                    clientToUpstreamFuture.cancel(true)
                    closeQuietly(clientSocket)
                    closeQuietly(upstream)
                } catch (_: InterruptedException) {
                    Thread.currentThread().interrupt()
                    clientToUpstreamFuture.cancel(true)
                } catch (_: Exception) {
                }
            } else if (fallbackThread != null) {
                try {
                    fallbackThread.join(5_000L)
                    if (fallbackThread.isAlive) {
                        closeQuietly(clientSocket)
                        closeQuietly(upstream)
                        fallbackThread.interrupt()
                    }
                } catch (_: InterruptedException) {
                    Thread.currentThread().interrupt()
                }
            }
        } catch (_: IOException) {
            if (!established) {
                writeBytesQuietly(clientOut, RESP_502_BAD_GATEWAY)
            }
        } finally {
            if (startGate.count > 0L) {
                startAborted.set(true)
                startGate.countDown()
            }
            closeQuietly(upstream)
            closeQuietly(clientSocket)
        }
    }

    /**
     * Handles an absolute-form plain `http://host[:port]/path` forward proxy request.
     * Production traffic always blocks loopback, unspecified, link-local, and private IP targets.
     */
    @JvmStatic
    fun handleHttpForward(
        method: String?,
        urlStr: String?,
        headers: Map<String, String>?,
        bodyBytes: ByteArray?,
        clientOut: OutputStream?,
        selfGatewayPort: Int,
    ) {
        handleHttpForward(method, urlStr, headers, bodyBytes, clientOut, selfGatewayPort, false)
    }

    /** Overload allowing loopback targets strictly in unit tests. */
    @JvmStatic
    fun handleHttpForward(
        method: String?,
        urlStr: String?,
        headers: Map<String, String>?,
        bodyBytes: ByteArray?,
        clientOut: OutputStream?,
        selfGatewayPort: Int,
        allowPrivateTargetsForTest: Boolean,
    ) {
        if (method == null || !isValidToken(method)) {
            writeBytesQuietly(clientOut, RESP_400_BAD_REQUEST)
            return
        }
        val parsed = parseHttpUrl(urlStr)
        if (parsed == null) {
            writeBytesQuietly(clientOut, RESP_400_BAD_REQUEST)
            return
        }
        if (isSelfLoop(parsed.host, parsed.port, selfGatewayPort)) {
            writeBytesQuietly(clientOut, RESP_403_FORBIDDEN)
            return
        }
        if (!allowPrivateTargetsForTest && isBlockedHostname(parsed.host)) {
            writeBytesQuietly(clientOut, RESP_403_FORBIDDEN)
            return
        }

        val resolvedAddrs: Array<InetAddress> = try {
            resolveAndValidateTargets(parsed.host, allowPrivateTargetsForTest)
        } catch (_: ForbiddenTargetException) {
            writeBytesQuietly(clientOut, RESP_403_FORBIDDEN)
            return
        } catch (_: IOException) {
            writeBytesQuietly(clientOut, RESP_502_BAD_GATEWAY)
            return
        }

        var upstream: Socket? = null
        try {
            upstream = connectUpstream(resolvedAddrs, parsed.port, HTTP_READ_TIMEOUT_MS, allowPrivateTargetsForTest)
        } catch (_: ForbiddenTargetException) {
            closeQuietly(upstream)
            writeBytesQuietly(clientOut, RESP_403_FORBIDDEN)
            return
        } catch (_: IOException) {
            closeQuietly(upstream)
            writeBytesQuietly(clientOut, RESP_502_BAD_GATEWAY)
            return
        }

        var sentAnyBytes = false
        try {
            val upstreamOut = upstream.getOutputStream()
            val upstreamIn = upstream.getInputStream()

            val requestHead = buildForwardRequestHead(method, parsed, headers, bodyBytes)
            upstreamOut.write(requestHead)
            if (bodyBytes != null && bodyBytes.isNotEmpty()) {
                upstreamOut.write(bodyBytes)
            }
            upstreamOut.flush()

            val buf = ByteArray(RELAY_BUFFER_SIZE)
            while (true) {
                val n = upstreamIn.read(buf)
                if (n == -1) break
                if (clientOut != null) {
                    clientOut.write(buf, 0, n)
                    sentAnyBytes = true
                }
            }
            clientOut?.flush()
        } catch (_: IOException) {
            if (!sentAnyBytes) {
                writeBytesQuietly(clientOut, RESP_502_BAD_GATEWAY)
            }
        } finally {
            closeQuietly(upstream)
        }
    }

    internal const val TUNNEL_IDLE_TIMEOUT_MS = 300_000

    @JvmStatic
    @Throws(IOException::class)
    fun configureTunnelSockets(clientSocket: Socket?, upstream: Socket?) {
        if (clientSocket != null) {
            clientSocket.soTimeout = TUNNEL_IDLE_TIMEOUT_MS
            try {
                clientSocket.tcpNoDelay = true
            } catch (_: IOException) {
            }
            try {
                clientSocket.keepAlive = true
            } catch (_: IOException) {
            }
        }
        if (upstream != null) {
            upstream.soTimeout = TUNNEL_IDLE_TIMEOUT_MS
            try {
                upstream.tcpNoDelay = true
            } catch (_: IOException) {
            }
            TcpKeepAlive.configure(upstream)
        }
    }

    @JvmStatic
    @Throws(IOException::class)
    fun validateResolvedAddresses(addrs: Array<out InetAddress?>?, allowPrivateTargetsForTest: Boolean) {
        if (addrs == null || addrs.isEmpty()) {
            throw IOException("No addresses resolved for host")
        }
        for (addr in addrs) {
            if (addr == null) {
                throw ForbiddenTargetException("Null resolved address")
            }
            if (!allowPrivateTargetsForTest && isBlockedAddress(addr)) {
                throw ForbiddenTargetException("Blocked private/loopback target")
            }
        }
    }

    /**
     * Interleaves IPv6 and IPv4 addresses starting from the OS-preferred first address family
     * (RFC 8305-style dual-stack fallback) while deduplicating identical addresses.
     */
    @JvmStatic
    fun orderDualStackAddresses(addrs: Array<InetAddress>?): Array<InetAddress> {
        if (addrs == null) {
            return emptyArray()
        }
        if (addrs.size <= 1) {
            return addrs
        }
        val seen = LinkedHashSet<InetAddress>()
        val primary = ArrayList<InetAddress>()
        val secondary = ArrayList<InetAddress>()
        val firstIsV6 = addrs[0] is Inet6Address
        for (addr in addrs) {
            if (!seen.add(addr)) {
                continue
            }
            if ((addr is Inet6Address) == firstIsV6) {
                primary.add(addr)
            } else {
                secondary.add(addr)
            }
        }
        val ordered = ArrayList<InetAddress>(primary.size + secondary.size)
        var pi = 0
        var si = 0
        while (pi < primary.size || si < secondary.size) {
            if (pi < primary.size) {
                ordered.add(primary[pi++])
            }
            if (si < secondary.size) {
                ordered.add(secondary[si++])
            }
        }
        return ordered.toTypedArray()
    }

    @Throws(IOException::class)
    private fun resolveAndValidateTargets(host: String, allowPrivateTargetsForTest: Boolean): Array<InetAddress> {
        val addrs = InetAddress.getAllByName(host)
        validateResolvedAddresses(addrs, allowPrivateTargetsForTest)
        return orderDualStackAddresses(addrs)
    }

    @JvmStatic
    @Throws(IOException::class)
    fun connectUpstream(
        resolvedAddrs: Array<InetAddress>?,
        port: Int,
        readTimeoutMs: Int,
        allowPrivateTargetsForTest: Boolean,
    ): Socket {
        return connectUpstream(resolvedAddrs, port, readTimeoutMs, allowPrivateTargetsForTest, DEFAULT_SOCKET_CONNECTOR)
    }

    @JvmStatic
    @Throws(IOException::class)
    fun connectUpstream(
        resolvedAddrs: Array<InetAddress>?,
        port: Int,
        readTimeoutMs: Int,
        allowPrivateTargetsForTest: Boolean,
        connector: SocketConnector?,
    ): Socket {
        validateResolvedAddresses(resolvedAddrs, allowPrivateTargetsForTest)
        val candidates = orderDualStackAddresses(resolvedAddrs)
        val dialer = connector ?: DEFAULT_SOCKET_CONNECTOR
        val deadlineNanos = System.nanoTime() + TimeUnit.MILLISECONDS.toNanos(CONNECT_TIMEOUT_MS.toLong())
        var lastErr: IOException? = null
        for (i in candidates.indices) {
            val addr = candidates[i]
            // Defense-in-depth: re-verify SSRF rules on every candidate before dialing.
            if (!allowPrivateTargetsForTest && isBlockedAddress(addr)) {
                throw ForbiddenTargetException("Blocked private/loopback target")
            }
            val remainingAttempts = candidates.size - i
            val remainingMs = TimeUnit.NANOSECONDS.toMillis(deadlineNanos - System.nanoTime())
            if (remainingMs <= 0L) {
                break
            }
            var attemptTimeoutMs: Int = if (remainingAttempts == 1) {
                minOf(CONNECT_TIMEOUT_MS.toLong(), maxOf(1L, remainingMs)).toInt()
            } else {
                val fairShare = maxOf(1L, remainingMs / remainingAttempts)
                minOf(minOf(fairShare, 5_000L), remainingMs).toInt()
            }
            if (attemptTimeoutMs < 1) {
                attemptTimeoutMs = 1
            }
            try {
                val sock = dialer.connect(addr, port, attemptTimeoutMs, readTimeoutMs)
                if (sock != null) {
                    return sock
                }
                lastErr = IOException("upstream connector returned null socket")
            } catch (fte: ForbiddenTargetException) {
                throw fte
            } catch (e: IOException) {
                lastErr = e
            }
        }
        throw lastErr ?: IOException("All upstream addresses failed")
    }

    private fun pumpStream(
        input: InputStream,
        output: OutputStream,
        dstSocket: Socket?,
        srcSocket: Socket?,
        onTrafficActivity: Runnable?,
    ) {
        val buf = ByteArray(RELAY_BUFFER_SIZE)
        var lastActivityNotifyNanos = 0L
        try {
            while (true) {
                val n = input.read(buf)
                if (n == -1) break
                if (n > 0 && onTrafficActivity != null) {
                    val now = System.nanoTime()
                    if (lastActivityNotifyNanos == 0L ||
                        now - lastActivityNotifyNanos >= ACTIVITY_NOTIFY_INTERVAL_NANOS
                    ) {
                        lastActivityNotifyNanos = now
                        try {
                            onTrafficActivity.run()
                        } catch (_: Throwable) {
                        }
                    }
                }
                output.write(buf, 0, n)
                output.flush()
            }
            if (dstSocket != null && !dstSocket.isClosed) {
                try {
                    dstSocket.shutdownOutput()
                } catch (_: IOException) {
                }
            }
        } catch (_: IOException) {
            // Unblock peer pump thread on abnormal socket error/reset.
            closeQuietly(srcSocket)
            closeQuietly(dstSocket)
        }
    }

    private fun buildForwardRequestHead(
        method: String,
        parsed: ParsedTarget,
        headers: Map<String, String>?,
        bodyBytes: ByteArray?,
    ): ByteArray {
        val connectionTokens = collectConnectionTokens(headers)
        val sb = StringBuilder()
        sb.append(method).append(' ').append(parsed.originTarget).append(" HTTP/1.1\r\n")

        var hasHost = false
        var wroteContentLength = false
        var hadChunked = false

        if (headers != null) {
            for ((rawName, rawVal) in headers) {
                val name = rawName.trim()
                if (!isValidToken(name)) {
                    continue
                }
                val value = sanitizeHeaderValue(rawVal)
                val lower = name.lowercase(Locale.US)
                if ("transfer-encoding" == lower && value.lowercase(Locale.US).contains("chunked")) {
                    hadChunked = true
                }
                if (HOP_BY_HOP_HEADERS.contains(lower) || connectionTokens.contains(lower)) {
                    continue
                }
                if ("host" == lower) {
                    if (value.isEmpty() || hasHost) {
                        continue
                    }
                    hasHost = true
                }
                if ("content-length" == lower) {
                    if ((bodyBytes != null && bodyBytes.isNotEmpty()) || wroteContentLength) {
                        continue
                    }
                    wroteContentLength = true
                }
                sb.append(name).append(": ").append(value).append("\r\n")
            }
        }

        if (!hasHost) {
            sb.append("Host: ").append(formatHostHeader(parsed.host, parsed.port)).append("\r\n")
        }
        if (bodyBytes != null && bodyBytes.isNotEmpty()) {
            sb.append("Content-Length: ").append(bodyBytes.size).append("\r\n")
        } else if (hadChunked && !wroteContentLength) {
            sb.append("Content-Length: 0\r\n")
        }
        sb.append("Connection: close\r\n\r\n")
        return sb.toString().toByteArray(StandardCharsets.ISO_8859_1)
    }

    private fun collectConnectionTokens(headers: Map<String, String>?): Set<String> {
        if (headers == null || headers.isEmpty()) {
            return emptySet()
        }
        var tokens: MutableSet<String>? = null
        for ((k, v) in headers) {
            if ("connection".equals(k.trim(), ignoreCase = true)) {
                val parts = v.split(',')
                for (p in parts) {
                    val tok = p.trim().lowercase(Locale.US)
                    if (tok.isNotEmpty()) {
                        if (tokens == null) {
                            tokens = HashSet()
                        }
                        tokens.add(tok)
                    }
                }
            }
        }
        return tokens ?: emptySet()
    }

    private fun parseConnectTarget(target: String?): ParsedTarget? {
        if (target == null || target.isEmpty() || hasControlOrWhitespace(target)) {
            return null
        }
        return parseAuthority(target, allowDefaultPort80 = false)
    }

    private fun parseHttpUrl(urlStr: String?): ParsedTarget? {
        if (urlStr == null || urlStr.length < 8 || hasControlOrWhitespace(urlStr)) {
            return null
        }
        if (!urlStr.regionMatches(0, "http://", 0, 7, ignoreCase = true)) {
            return null
        }
        val rest = urlStr.substring(7)
        var delim = -1
        for (i in rest.indices) {
            val c = rest[i]
            if (c == '/' || c == '?' || c == '#') {
                delim = i
                break
            }
        }
        val authority = if (delim >= 0) rest.substring(0, delim) else rest
        if (authority.indexOf('@') >= 0) {
            return null
        }
        val originTarget = if (delim < 0 || rest[delim] == '#') {
            "/"
        } else {
            val hashIdx = rest.indexOf('#', delim)
            val pathAndQuery = if (hashIdx >= 0) rest.substring(delim, hashIdx) else rest.substring(delim)
            if (pathAndQuery.startsWith("/")) pathAndQuery else "/$pathAndQuery"
        }
        val auth = parseAuthority(authority, allowDefaultPort80 = true) ?: return null
        return ParsedTarget(auth.host, auth.port, originTarget)
    }

    private fun parseAuthority(authority: String?, allowDefaultPort80: Boolean): ParsedTarget? {
        if (authority == null || authority.isEmpty() || hasControlOrWhitespace(authority)) {
            return null
        }
        val host: String
        val port: Int
        if (authority.startsWith("[")) {
            val closeIdx = authority.indexOf(']')
            if (closeIdx <= 1) {
                return null
            }
            host = authority.substring(1, closeIdx)
            if (closeIdx == authority.length - 1) {
                if (!allowDefaultPort80) {
                    return null
                }
                port = 80
            } else {
                if (authority[closeIdx + 1] != ':') {
                    return null
                }
                port = parsePort(authority.substring(closeIdx + 2))
                if (port < 0) {
                    return null
                }
            }
        } else {
            if (authority.indexOf('[') >= 0 || authority.indexOf(']') >= 0) {
                return null
            }
            val firstColon = authority.indexOf(':')
            val lastColon = authority.lastIndexOf(':')
            if (firstColon < 0) {
                if (!allowDefaultPort80) {
                    return null
                }
                host = authority
                port = 80
            } else if (firstColon == 0 || firstColon != lastColon) {
                return null
            } else {
                host = authority.substring(0, firstColon)
                port = parsePort(authority.substring(firstColon + 1))
                if (port < 0) {
                    return null
                }
            }
        }

        if (!isValidHost(host)) {
            return null
        }
        return ParsedTarget(host, port, null)
    }

    private fun parsePort(portStr: String?): Int {
        if (portStr == null || portStr.isEmpty() || portStr.length > 5) {
            return -1
        }
        for (i in portStr.indices) {
            val c = portStr[i]
            if (c < '0' || c > '9') {
                return -1
            }
        }
        val port = portStr.toInt()
        return if (port in 1..65535) port else -1
    }

    private fun isValidHost(host: String?): Boolean {
        if (host == null || host.isEmpty() || hasControlOrWhitespace(host)) {
            return false
        }
        for (i in host.indices) {
            val c = host[i]
            if (c == '/' || c == '\\' || c == '?' || c == '#' || c == '@' || c == '[' || c == ']') {
                return false
            }
        }
        return true
    }

    private fun hasControlOrWhitespace(s: String): Boolean {
        for (i in s.indices) {
            val c = s[i]
            if (c.code <= 0x20 || c.code == 0x7f || c.isWhitespace()) {
                return true
            }
        }
        return false
    }

    private fun isValidToken(s: String?): Boolean {
        if (s == null || s.isEmpty()) {
            return false
        }
        for (i in s.indices) {
            val c = s[i]
            if (c.code <= 0x20 || c.code >= 0x7f || "()<>@,;:\\\"/[]?={}".indexOf(c) >= 0) {
                return false
            }
        }
        return true
    }

    private fun sanitizeHeaderValue(value: String): String {
        val sb = StringBuilder(value.length)
        for (i in value.indices) {
            val c = value[i]
            if (c == '\r' || c == '\n' || c == '\u0000') {
                sb.append(' ')
            } else {
                sb.append(c)
            }
        }
        return sb.toString().trim()
    }

    private fun formatHostHeader(host: String, port: Int): String {
        val h = if (host.indexOf(':') >= 0) "[$host]" else host
        return if (port == 80) h else "$h:$port"
    }

    @JvmStatic
    fun isBlockedHostname(host: String?): Boolean {
        if (host == null) {
            return true
        }
        var norm = host.trim().lowercase(Locale.US)
        if (norm.startsWith("[") && norm.endsWith("]") && norm.length >= 2) {
            norm = norm.substring(1, norm.length - 1)
        }
        while (norm.endsWith(".")) {
            norm = norm.substring(0, norm.length - 1)
        }
        if (norm.isEmpty()) {
            return true
        }
        // RFC 6874 IPv6 zone IDs only exist for non-global (link-local) scopes.
        if (norm.indexOf('%') >= 0) {
            return true
        }
        return norm == "localhost" ||
            norm.endsWith(".localhost") ||
            norm == "0.0.0.0" ||
            norm == "::" ||
            norm == "::1" ||
            norm == "0:0:0:0:0:0:0:0" ||
            norm == "0:0:0:0:0:0:0:1"
    }

    @JvmStatic
    fun isBlockedAddress(addr: InetAddress?): Boolean {
        if (addr == null) {
            return true
        }
        if (addr.isAnyLocalAddress ||
            addr.isLoopbackAddress ||
            addr.isLinkLocalAddress ||
            addr.isSiteLocalAddress ||
            addr.isMulticastAddress
        ) {
            return true
        }
        val bytes = addr.address ?: return true
        if (bytes.size == 4) {
            return isBlockedIpv4(
                bytes[0].toInt() and 0xFF,
                bytes[1].toInt() and 0xFF,
                bytes[2].toInt() and 0xFF,
                bytes[3].toInt() and 0xFF,
            )
        }
        if (bytes.size == 16) {
            val b0 = bytes[0].toInt() and 0xFF
            val b1 = bytes[1].toInt() and 0xFF
            // fc00::/7 Unique Local Addresses (fc00:: - fdff::)
            if ((b0 and 0xFE) == 0xFC) {
                return true
            }
            // fe80::/10 link-local and fec0::/10 deprecated site-local
            if (b0 == 0xFE && ((b1 and 0xC0) == 0x80 || (b1 and 0xC0) == 0xC0)) {
                return true
            }
            // ff00::/8 multicast
            if (b0 == 0xFF) {
                return true
            }
            var zeroFirst10 = true
            for (i in 0 until 10) {
                if (bytes[i].toInt() != 0) {
                    zeroFirst10 = false
                    break
                }
            }
            if (zeroFirst10) {
                val b10 = bytes[10].toInt() and 0xFF
                val b11 = bytes[11].toInt() and 0xFF
                if (b10 == 0xFF && b11 == 0xFF) {
                    // ::ffff:0:0/96 IPv4-mapped IPv6
                    return isBlockedIpv4(
                        bytes[12].toInt() and 0xFF,
                        bytes[13].toInt() and 0xFF,
                        bytes[14].toInt() and 0xFF,
                        bytes[15].toInt() and 0xFF,
                    )
                }
                if (b10 == 0 && b11 == 0) {
                    val b12 = bytes[12].toInt() and 0xFF
                    val b13 = bytes[13].toInt() and 0xFF
                    val b14 = bytes[14].toInt() and 0xFF
                    val b15 = bytes[15].toInt() and 0xFF
                    if (b12 == 0 && b13 == 0 && b14 == 0 && (b15 == 0 || b15 == 1)) {
                        return true
                    }
                    return isBlockedIpv4(b12, b13, b14, b15)
                }
            }
            // IPv4-translated addresses ::ffff:0:0:0/96 (RFC 2765)
            if (b0 == 0 && b1 == 0 && bytes[2].toInt() == 0 && bytes[3].toInt() == 0 &&
                bytes[4].toInt() == 0 && bytes[5].toInt() == 0 && bytes[6].toInt() == 0 && bytes[7].toInt() == 0 &&
                (bytes[8].toInt() and 0xFF) == 0xFF && (bytes[9].toInt() and 0xFF) == 0xFF &&
                bytes[10].toInt() == 0 && bytes[11].toInt() == 0
            ) {
                return isBlockedIpv4(
                    bytes[12].toInt() and 0xFF,
                    bytes[13].toInt() and 0xFF,
                    bytes[14].toInt() and 0xFF,
                    bytes[15].toInt() and 0xFF,
                )
            }
            // 6to4 prefix 2002::/16 (embeds IPv4 in bytes 2..5)
            if (b0 == 0x20 && b1 == 0x02) {
                return isBlockedIpv4(
                    bytes[2].toInt() and 0xFF,
                    bytes[3].toInt() and 0xFF,
                    bytes[4].toInt() and 0xFF,
                    bytes[5].toInt() and 0xFF,
                )
            }
            // Teredo prefix 2001:0000::/32 (can tunnel to internal IPv4)
            if (b0 == 0x20 && b1 == 0x01 && bytes[2].toInt() == 0 && bytes[3].toInt() == 0) {
                return true
            }
            // NAT64 well-known prefix 64:ff9b::/96 and local-use 64:ff9b:1::/48 (RFC 8215)
            if (b0 == 0x00 && b1 == 0x64 &&
                (bytes[2].toInt() and 0xFF) == 0xFF &&
                (bytes[3].toInt() and 0xFF) == 0x9B
            ) {
                if (bytes[4].toInt() == 0 && (bytes[5].toInt() and 0xFF) == 0x01) {
                    return true
                }
                var zeroMid = true
                for (i in 4 until 12) {
                    if (bytes[i].toInt() != 0) {
                        zeroMid = false
                        break
                    }
                }
                if (zeroMid) {
                    return isBlockedIpv4(
                        bytes[12].toInt() and 0xFF,
                        bytes[13].toInt() and 0xFF,
                        bytes[14].toInt() and 0xFF,
                        bytes[15].toInt() and 0xFF,
                    )
                }
            }
            return false
        }
        return true
    }

    private fun isBlockedIpv4(b0: Int, b1: Int, b2: Int, b3: Int): Boolean {
        if (b0 == 0) return true                       // 0.0.0.0/8 (unspecified)
        if (b0 == 10) return true                      // 10.0.0.0/8 (RFC 1918)
        if (b0 == 100 && b1 in 64..127) return true    // 100.64.0.0/10 (CGNAT / Alibaba IMDS 100.100.100.200)
        if (b0 == 127) return true                     // 127.0.0.0/8 (loopback)
        if (b0 == 169 && b1 == 254) return true        // 169.254.0.0/16 (link-local / metadata)
        if (b0 == 172 && b1 in 16..31) return true     // 172.16.0.0/12 (RFC 1918)
        if (b0 == 192 && b1 == 0 && b2 == 0) return true // 192.0.0.0/24 (IETF protocol assignments)
        if (b0 == 192 && b1 == 168) return true        // 192.168.0.0/16 (RFC 1918)
        if (b0 == 198 && (b1 == 18 || b1 == 19)) return true // 198.18.0.0/15 (benchmarking)
        if (b0 >= 224) return true                     // 224.0.0.0/4 multicast & 240.0.0.0/4 reserved
        return false
    }

    private fun isSelfLoop(host: String?, port: Int, selfGatewayPort: Int): Boolean {
        if (selfGatewayPort <= 0 || port != selfGatewayPort || host == null) {
            return false
        }
        var norm = host.trim().lowercase(Locale.US)
        if (norm.startsWith("[") && norm.endsWith("]") && norm.length >= 2) {
            norm = norm.substring(1, norm.length - 1)
        }
        return norm == "127.0.0.1" ||
            norm == "localhost" ||
            norm == "::1" ||
            norm == "0:0:0:0:0:0:0:1" ||
            norm == "::ffff:127.0.0.1" ||
            norm == "0.0.0.0" ||
            norm == "::"
    }

    private fun writeBytesQuietly(out: OutputStream?, data: ByteArray?) {
        if (out == null || data == null) {
            return
        }
        try {
            out.write(data)
            out.flush()
        } catch (_: IOException) {
        }
    }

    private fun closeQuietly(sock: Socket?) {
        if (sock == null) {
            return
        }
        try {
            sock.close()
        } catch (_: IOException) {
        }
    }
}

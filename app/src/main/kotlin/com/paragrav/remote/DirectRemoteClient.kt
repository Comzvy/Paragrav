package com.paragrav.remote

import com.paragrav.net.TcpKeepAlive
import org.json.JSONObject
import java.io.BufferedInputStream
import java.io.ByteArrayOutputStream
import java.io.IOException
import java.io.InputStream
import java.io.OutputStream
import java.net.InetSocketAddress
import java.net.Socket
import java.nio.charset.StandardCharsets
import java.util.Locale
import java.util.concurrent.Callable
import java.util.concurrent.Future
import java.util.concurrent.LinkedBlockingQueue
import java.util.concurrent.RejectedExecutionException
import java.util.concurrent.SynchronousQueue
import java.util.concurrent.ThreadPoolExecutor
import java.util.concurrent.TimeUnit
import javax.net.ssl.HttpsURLConnection
import javax.net.ssl.SNIHostName
import javax.net.ssl.SSLPeerUnverifiedException
import javax.net.ssl.SSLSocket
import javax.net.ssl.SSLSocketFactory

/**
 * Pure-JVM Direct / LAN / Tunnel Remote Client & Reverse Proxy for account-free
 * (BYOK-only / Without Account) Android <-> Desktop Remote Control.
 *
 * Security & architecture properties:
 * - Connects directly over raw TCP (`http://` on LAN/Tailscale) or TLS with SNI +
 *   strict `HostnameVerifier` (`https://` on Tailscale Serve / Cloudflare Tunnel / reverse proxy),
 *   so Android WebView stays strictly pinned to `http://127.0.0.1:<relayPort>` without weakening
 *   `network_security_config.xml` (`cleartextTrafficPermitted="false"` outside loopback).
 * - Authenticates every upstream HTTP & WebSocket request with `X-Paragrav-Remote-Token`
 *   in native code; the pairing token is NEVER exposed to WebView URLs, JS, cookies, or logs.
 * - Rewrites upstream Desktop HTML origins to `http://127.0.0.1:<relayPort>` and injects
 *   Android's `window.__AG_DIRECT_REMOTE__`, `window.__AG_REMOTE_TARGET__`, and
 *   `window.__AG_REMOTE_BRIDGE_TOKEN__` globals while streaming SSE, ConnectRPC, and
 *   WebSocket frames with zero buffering.
 */
object DirectRemoteClient {

    const val CLIENT_TYPE_ANDROID_DIRECT: String = "android-direct"
    private const val REMOTE_INFO_PATH = "/__paragrav_remote_info"
    private const val REMOTE_HEALTH_PATH = "/__paragrav_health"
    private const val HEADER_REMOTE_TOKEN = "X-Paragrav-Remote-Token"
    private const val HEADER_CLIENT_TYPE = "X-Paragrav-Client"
    private const val HEADER_CLIENT_ID = "X-Paragrav-Client-Id"

    private const val DEFAULT_CONNECT_TIMEOUT_MS = 5_000
    private const val DEFAULT_HEADER_READ_TIMEOUT_MS = 30_000
    private const val WS_IDLE_TIMEOUT_MS = 10 * 60 * 1000
    private const val MAX_REQUEST_BODY_BYTES = 64 * 1024 * 1024 // 64 MiB
    private const val MAX_REWRITE_HTML_BYTES = 16 * 1024 * 1024 // 16 MiB
    private const val MAX_PROBE_BODY_BYTES = 256 * 1024 // 256 KiB

    private val PROBE_EXECUTOR = ThreadPoolExecutor(
        2,
        6,
        30L,
        TimeUnit.SECONDS,
        LinkedBlockingQueue(32),
        RelayCodec.namedDaemonFactory("AgyDirectProbe"),
    ).apply { allowCoreThreadTimeOut(true) }

    private val WS_PUMP_EXECUTOR = ThreadPoolExecutor(
        0,
        32,
        30L,
        TimeUnit.SECONDS,
        SynchronousQueue(),
        RelayCodec.namedDaemonFactory("AgyDirectWsC2U"),
        ThreadPoolExecutor.AbortPolicy(),
    )

    private val HOP_BY_HOP_REQUEST_HEADERS = setOf(
        "connection",
        "keep-alive",
        "proxy-authenticate",
        "proxy-authorization",
        "te",
        "trailer",
        "transfer-encoding",
        "upgrade",
        "host",
        "origin",
        "referer",
        "cookie",
        "x-paragrav-remote-token",
        "x-paragrav-client",
        "x-paragrav-client-id",
    )

    private val HOP_BY_HOP_RESPONSE_HEADERS = setOf(
        "connection",
        "keep-alive",
        "proxy-authenticate",
        "proxy-authorization",
        "te",
        "trailer",
        "upgrade",
    )

    data class ProbeResult(
        @JvmField val online: Boolean,
        @JvmField val tokenExpired: Boolean,
        @JvmField val name: String,
        @JvmField val version: String,
        @JvmField val authMode: String,
        @JvmField val error: String,
    )

    private data class UpstreamHead(
        val statusLine: String,
        val statusCode: Int,
        val headers: List<Pair<String, String>>,
    ) {
        fun firstHeader(nameLower: String): String? =
            headers.firstOrNull { it.first.equals(nameLower, ignoreCase = true) }?.second
    }

    /**
     * Probes a single Direct / LAN / Tunnel Desktop host using `X-Paragrav-Remote-Token`
     * without requiring any Google OAuth session.
     */
    @JvmStatic
    fun probe(target: RemoteDesktopManager.DirectRemoteTarget, timeoutMs: Int = 3_500): ProbeResult {
        val primary = probePath(target, REMOTE_INFO_PATH, timeoutMs)
        if (primary.statusCode == 200) {
            return parseInfoProbe(target, primary.body)
        }
        if (primary.statusCode == 401 || primary.statusCode == 403) {
            return ProbeResult(
                online = false,
                tokenExpired = true,
                name = target.defaultName,
                version = "",
                authMode = "",
                error = "Direct pairing token expired or was rotated on Desktop. Re-scan the QR code on Desktop.",
            )
        }
        if (primary.statusCode == 404) {
            // Backwards compatibility with older Paragrav Desktop builds without /__paragrav_remote_info
            val fallback = probePath(target, REMOTE_HEALTH_PATH, timeoutMs)
            if (fallback.statusCode == 200) {
                return ProbeResult(
                    online = true,
                    tokenExpired = false,
                    name = target.defaultName,
                    version = "",
                    authMode = "byok_only",
                    error = "",
                )
            }
            if (fallback.statusCode == 401 || fallback.statusCode == 403) {
                return ProbeResult(
                    online = false,
                    tokenExpired = true,
                    name = target.defaultName,
                    version = "",
                    authMode = "",
                    error = "Direct pairing token expired or was rotated on Desktop. Re-scan the QR code on Desktop.",
                )
            }
        }
        val errMsg = primary.error.ifEmpty {
            if (primary.statusCode > 0) {
                "Desktop returned HTTP ${primary.statusCode} at ${target.origin}."
            } else {
                "Cannot reach Desktop at ${target.origin}. Make sure Direct Remote Control is enabled and both devices are on the same network or tunnel."
            }
        }
        return ProbeResult(
            online = false,
            tokenExpired = false,
            name = target.defaultName,
            version = "",
            authMode = "",
            error = errMsg,
        )
    }

    /**
     * Concurrently probes saved Direct Desktops and formats each result in the same
     * JSON shape used by Remote Control discovery (`instances` array).
     */
    @JvmStatic
    fun probeAll(targets: List<RemoteDesktopManager.DirectRemoteTarget>): List<JSONObject> {
        if (targets.isEmpty()) return emptyList()
        val futures = ArrayList<Future<ProbeResult>>(targets.size)
        for (t in targets) {
            futures.add(
                PROBE_EXECUTOR.submit(
                    Callable { probe(t, 3_000) },
                ),
            )
        }
        val deadlineMs = System.currentTimeMillis() + 4_500L
        val out = ArrayList<JSONObject>(targets.size)
        for (i in targets.indices) {
            val t = targets[i]
            val res = try {
                val rem = maxOf(80L, deadlineMs - System.currentTimeMillis())
                futures[i].get(rem, TimeUnit.MILLISECONDS)
            } catch (_: Throwable) {
                futures[i].cancel(true)
                ProbeResult(
                    online = false,
                    tokenExpired = false,
                    name = t.defaultName,
                    version = "",
                    authMode = "",
                    error = "Probe timed out",
                )
            }
            val item = JSONObject()
            item.put("uuid", t.id)
            item.put("name", res.name.ifEmpty { t.defaultName })
            item.put("version", res.version)
            item.put("status", if (res.online) "online" else "offline")
            item.put("mode", "direct")
            item.put("url", t.origin)
            item.put("authMode", res.authMode)
            item.put("tokenExpired", res.tokenExpired)
            if (!res.online && res.error.isNotEmpty()) {
                item.put("error", res.error)
            }
            out.add(item)
        }
        return out
    }

    /**
     * Reverse-proxies a single HTTP request from Android's loopback [RemoteRelayServer]
     * to the paired Desktop `RemoteHost` over TCP or verified TLS.
     */
    @Throws(IOException::class)
    fun proxyHttp(
        target: RemoteDesktopManager.DirectRemoteTarget,
        method: String,
        rawTarget: String,
        clientHeaders: Map<String, String>,
        clientInput: BufferedInputStream,
        clientOut: OutputStream,
        relayOrigin: String,
        relayWsOrigin: String,
        rewriteHtml: Boolean,
        bootInjectSnippet: String,
        setSessionCookieValue: String?,
        sessionId: String,
        activeSockets: MutableSet<Socket>,
    ) {
        val bodyBytes = try {
            readClientRequestBody(clientInput, clientHeaders)
        } catch (tooBig: PayloadTooLargeException) {
            writeErrorHttp(clientOut, 413, "Payload Too Large", tooBig.message ?: "Request body too large")
            return
        }

        val upstreamTarget = if (rewriteHtml) stripInternalBootParams(rawTarget) else rawTarget
        val upstreamSock = try {
            openUpstreamSocket(target, DEFAULT_CONNECT_TIMEOUT_MS, DEFAULT_HEADER_READ_TIMEOUT_MS)
        } catch (e: IOException) {
            writeErrorHttp(
                clientOut,
                502,
                "Bad Gateway",
                "Unable to connect to Desktop at ${target.origin}: ${e.message ?: e.javaClass.simpleName}",
            )
            return
        }

        activeSockets.add(upstreamSock)
        try {
            val upOut = upstreamSock.getOutputStream()
            val reqHead = StringBuilder(512)
            reqHead.append(method).append(' ').append(upstreamTarget).append(" HTTP/1.1\r\n")
            reqHead.append("Host: ").append(target.hostHeader()).append("\r\n")
            reqHead.append("Origin: ").append(target.origin).append("\r\n")
            reqHead.append(HEADER_REMOTE_TOKEN).append(": ").append(target.token).append("\r\n")
            reqHead.append(HEADER_CLIENT_TYPE).append(": ").append(CLIENT_TYPE_ANDROID_DIRECT).append("\r\n")
            if (sessionId.isNotEmpty()) {
                reqHead.append(HEADER_CLIENT_ID).append(": ").append(sanitizeHeaderValue(sessionId)).append("\r\n")
            }
            reqHead.append("Connection: close\r\n")

            var sentAcceptEncoding = false
            for ((k, v) in clientHeaders) {
                val lower = k.lowercase(Locale.US)
                if (lower in HOP_BY_HOP_REQUEST_HEADERS || lower == "content-length") {
                    continue
                }
                if (lower == "accept-encoding") {
                    if (rewriteHtml) {
                        reqHead.append("Accept-Encoding: identity\r\n")
                        sentAcceptEncoding = true
                        continue
                    }
                    sentAcceptEncoding = true
                }
                reqHead.append(k).append(": ").append(sanitizeHeaderValue(v)).append("\r\n")
            }
            if (rewriteHtml && !sentAcceptEncoding) {
                reqHead.append("Accept-Encoding: identity\r\n")
            }
            if (bodyBytes.isNotEmpty() || methodNeedsContentLength(method)) {
                reqHead.append("Content-Length: ").append(bodyBytes.size).append("\r\n")
            }
            reqHead.append("\r\n")

            upOut.write(reqHead.toString().toByteArray(StandardCharsets.US_ASCII))
            if (bodyBytes.isNotEmpty()) {
                upOut.write(bodyBytes)
            }
            upOut.flush()

            val upIn = BufferedInputStream(upstreamSock.getInputStream(), 16 * 1024)
            val head = readUpstreamHead(upIn)
            if (head == null) {
                writeErrorHttp(clientOut, 502, "Bad Gateway", "Desktop closed connection before sending headers")
                return
            }

            val headOnly = "HEAD".equals(method, ignoreCase = true)
            val hasNoBody = headOnly ||
                head.statusCode in 100..199 ||
                head.statusCode == 204 ||
                head.statusCode == 304

            val contentType = (head.firstHeader("content-type") ?: "").lowercase(Locale.US)
            val contentEncoding = (head.firstHeader("content-encoding") ?: "").trim().lowercase(Locale.US)
            val isChunked = (head.firstHeader("transfer-encoding") ?: "")
                .lowercase(Locale.US)
                .contains("chunked")
            val contentLength = head.firstHeader("content-length")?.trim()?.toLongOrNull() ?: -1L

            val shouldRewriteHtml = rewriteHtml &&
                head.statusCode == 200 &&
                contentType.contains("text/html") &&
                (contentEncoding.isEmpty() || contentEncoding == "identity")

            if (shouldRewriteHtml) {
                val rawBody = if (hasNoBody) {
                    ByteArray(0)
                } else {
                    readBoundedResponseBody(upIn, isChunked, contentLength, MAX_REWRITE_HTML_BYTES)
                }
                val rewrittenHtml = if (hasNoBody) {
                    ""
                } else {
                    rewriteDirectHtml(
                        html = String(rawBody, StandardCharsets.UTF_8),
                        target = target,
                        relayOrigin = relayOrigin,
                        relayWsOrigin = relayWsOrigin,
                        bootInjectSnippet = bootInjectSnippet,
                    )
                }
                val outBytes = rewrittenHtml.toByteArray(StandardCharsets.UTF_8)
                val respHead = StringBuilder(512)
                respHead.append(head.statusLine).append("\r\n")
                var sawContentType = false
                for ((hk, hv) in head.headers) {
                    val lower = hk.lowercase(Locale.US)
                    if (lower in HOP_BY_HOP_RESPONSE_HEADERS ||
                        lower == "content-length" ||
                        lower == "transfer-encoding" ||
                        lower == "cache-control" ||
                        lower == "set-cookie"
                    ) {
                        continue
                    }
                    if (lower == "content-type") {
                        sawContentType = true
                    }
                    val nextVal = rewriteHeaderValue(lower, hv, target, relayOrigin, relayWsOrigin)
                    respHead.append(hk).append(": ").append(nextVal).append("\r\n")
                }
                if (!sawContentType) {
                    respHead.append("Content-Type: text/html; charset=UTF-8\r\n")
                }
                respHead.append("Cache-Control: no-store\r\n")
                if (!setSessionCookieValue.isNullOrEmpty()) {
                    respHead.append("Set-Cookie: ")
                        .append(RemoteRelayServer.SESSION_COOKIE_NAME)
                        .append('=').append(setSessionCookieValue)
                        .append("; HttpOnly; SameSite=Strict; Path=/\r\n")
                }
                respHead.append("Content-Length: ").append(outBytes.size).append("\r\n")
                respHead.append("Connection: close\r\n\r\n")
                clientOut.write(respHead.toString().toByteArray(StandardCharsets.US_ASCII))
                if (!headOnly) {
                    clientOut.write(outBytes)
                }
                clientOut.flush()
                return
            }

            // Streaming pass-through path (JS/CSS/binary assets, ConnectRPC unary & streaming, SSE).
            val respHead = StringBuilder(512)
            respHead.append(head.statusLine).append("\r\n")
            for ((hk, hv) in head.headers) {
                val lower = hk.lowercase(Locale.US)
                if (lower in HOP_BY_HOP_RESPONSE_HEADERS) continue
                if (lower == "set-cookie" && hv.contains("paragrav_remote_session=", ignoreCase = true)) {
                    continue
                }
                val nextVal = rewriteHeaderValue(lower, hv, target, relayOrigin, relayWsOrigin)
                respHead.append(hk).append(": ").append(nextVal).append("\r\n")
            }
            if (!setSessionCookieValue.isNullOrEmpty() && head.statusCode in 200..399) {
                respHead.append("Set-Cookie: ")
                    .append(RemoteRelayServer.SESSION_COOKIE_NAME)
                    .append('=').append(setSessionCookieValue)
                    .append("; HttpOnly; SameSite=Strict; Path=/\r\n")
            }
            respHead.append("Connection: close\r\n\r\n")
            clientOut.write(respHead.toString().toByteArray(StandardCharsets.US_ASCII))
            clientOut.flush()

            if (hasNoBody) {
                return
            }

            // Disable read timeout during body streaming so long-lived SSE / ConnectRPC streams stay open.
            upstreamSock.soTimeout = 0
            val buf = ByteArray(16 * 1024)
            if (contentLength >= 0 && !isChunked) {
                var remaining = contentLength
                while (remaining > 0) {
                    val toRead = minOf(buf.size.toLong(), remaining).toInt()
                    val n = upIn.read(buf, 0, toRead)
                    if (n == -1) break
                    clientOut.write(buf, 0, n)
                    clientOut.flush()
                    remaining -= n.toLong()
                }
            } else {
                var n: Int
                while (upIn.read(buf).also { n = it } != -1) {
                    clientOut.write(buf, 0, n)
                    clientOut.flush()
                }
            }
        } finally {
            activeSockets.remove(upstreamSock)
            closeQuietly(upstreamSock)
        }
    }

    /**
     * Tunnels a WebSocket upgrade (`/connect-websocket`, etc.) transparently between Android's
     * WebView (`127.0.0.1:<relayPort>`) and Desktop's `RemoteHost` with `X-Paragrav-Remote-Token`.
     */
    @Throws(IOException::class)
    fun proxyWebSocket(
        target: RemoteDesktopManager.DirectRemoteTarget,
        rawTarget: String,
        clientHeaders: Map<String, String>,
        clientSock: Socket,
        clientInput: BufferedInputStream,
        clientOut: OutputStream,
        sessionId: String,
        activeSockets: MutableSet<Socket>,
    ) {
        val upstreamSock = try {
            openUpstreamSocket(target, DEFAULT_CONNECT_TIMEOUT_MS, DEFAULT_HEADER_READ_TIMEOUT_MS)
        } catch (e: IOException) {
            writeErrorHttp(
                clientOut,
                502,
                "Bad Gateway",
                "Unable to open Desktop WebSocket at ${target.origin}: ${e.message ?: e.javaClass.simpleName}",
            )
            return
        }

        activeSockets.add(upstreamSock)
        try {
            val upOut = upstreamSock.getOutputStream()
            val req = StringBuilder(512)
            req.append("GET ").append(rawTarget).append(" HTTP/1.1\r\n")
            req.append("Host: ").append(target.hostHeader()).append("\r\n")
            req.append("Origin: ").append(target.origin).append("\r\n")
            req.append("Upgrade: websocket\r\n")
            req.append("Connection: Upgrade\r\n")
            req.append(HEADER_REMOTE_TOKEN).append(": ").append(target.token).append("\r\n")
            req.append(HEADER_CLIENT_TYPE).append(": ").append(CLIENT_TYPE_ANDROID_DIRECT).append("\r\n")
            if (sessionId.isNotEmpty()) {
                req.append(HEADER_CLIENT_ID).append(": ").append(sanitizeHeaderValue(sessionId)).append("\r\n")
            }
            for (wsHdr in listOf(
                "sec-websocket-key",
                "sec-websocket-version",
                "sec-websocket-protocol",
                "sec-websocket-extensions",
                "user-agent",
            )) {
                val v = clientHeaders[wsHdr]
                if (!v.isNullOrEmpty()) {
                    req.append(wsHdr).append(": ").append(sanitizeHeaderValue(v)).append("\r\n")
                }
            }
            req.append("\r\n")
            upOut.write(req.toString().toByteArray(StandardCharsets.US_ASCII))
            upOut.flush()

            val upIn = BufferedInputStream(upstreamSock.getInputStream(), 16 * 1024)
            val head = readUpstreamHead(upIn)
            if (head == null) {
                writeErrorHttp(clientOut, 502, "Bad Gateway", "Desktop closed WebSocket handshake")
                return
            }

            val respHead = StringBuilder(256)
            respHead.append(head.statusLine).append("\r\n")
            for ((hk, hv) in head.headers) {
                if (hk.equals("set-cookie", ignoreCase = true) &&
                    hv.contains("paragrav_remote_session=", ignoreCase = true)
                ) {
                    continue
                }
                respHead.append(hk).append(": ").append(hv).append("\r\n")
            }
            respHead.append("\r\n")
            clientOut.write(respHead.toString().toByteArray(StandardCharsets.US_ASCII))
            clientOut.flush()

            if (head.statusCode != 101) {
                val buf = ByteArray(4096)
                var n: Int
                while (upIn.read(buf).also { n = it } != -1) {
                    clientOut.write(buf, 0, n)
                    clientOut.flush()
                }
                return
            }

            // Upgraded to WebSocket: apply bounded idle timeouts on both legs and pump via bounded executor.
            clientSock.soTimeout = WS_IDLE_TIMEOUT_MS
            upstreamSock.soTimeout = WS_IDLE_TIMEOUT_MS

            val c2uFuture = try {
                WS_PUMP_EXECUTOR.submit {
                    try {
                        val buf = ByteArray(16 * 1024)
                        var n: Int
                        while (clientInput.read(buf).also { n = it } != -1) {
                            upOut.write(buf, 0, n)
                            upOut.flush()
                        }
                    } catch (_: Throwable) {
                    } finally {
                        closeQuietly(upstreamSock)
                    }
                }
            } catch (_: RejectedExecutionException) {
                writeErrorHttp(clientOut, 503, "Service Unavailable", "WebSocket pump pool saturated")
                return
            }

            try {
                val buf = ByteArray(16 * 1024)
                var n: Int
                while (upIn.read(buf).also { n = it } != -1) {
                    clientOut.write(buf, 0, n)
                    clientOut.flush()
                }
            } catch (_: Throwable) {
            } finally {
                closeQuietly(clientSock)
                closeQuietly(upstreamSock)
                try {
                    c2uFuture.get(1_000, TimeUnit.MILLISECONDS)
                } catch (_: InterruptedException) {
                    c2uFuture.cancel(true)
                    Thread.currentThread().interrupt()
                } catch (_: Throwable) {
                    c2uFuture.cancel(true)
                }
            }
        } finally {
            activeSockets.remove(upstreamSock)
            closeQuietly(upstreamSock)
        }
    }

    /**
     * Rewrites Desktop HTML so all absolute origin/WebSocket references point to Android's
     * loopback relay origin (`http://127.0.0.1:<relayPort>` / `ws://127.0.0.1:<relayPort>`)
     * and injects Android Direct Remote globals at the top of `<head>`.
     */
    @JvmStatic
    internal fun rewriteDirectHtml(
        html: String,
        target: RemoteDesktopManager.DirectRemoteTarget,
        relayOrigin: String,
        relayWsOrigin: String,
        bootInjectSnippet: String,
    ): String {
        var out = html
        val desktopOrigin = target.origin
        val desktopWsOrigin = target.wsOrigin()

        if (desktopOrigin.isNotEmpty() && desktopOrigin != relayOrigin) {
            out = out.replace(desktopOrigin, relayOrigin)
        }
        if (desktopWsOrigin.isNotEmpty() && desktopWsOrigin != relayWsOrigin) {
            out = out.replace(desktopWsOrigin, relayWsOrigin)
        }
        // Also handle explicit :80 or :443 variants if upstream echoed them
        val explicitOrigin = "${target.scheme}://${target.host}:${target.port}"
        if (explicitOrigin != desktopOrigin && explicitOrigin != relayOrigin) {
            out = out.replace(explicitOrigin, relayOrigin)
        }
        val explicitWs = (if (target.scheme == "https") "wss" else "ws") + "://${target.host}:${target.port}"
        if (explicitWs != desktopWsOrigin && explicitWs != relayWsOrigin) {
            out = out.replace(explicitWs, relayWsOrigin)
        }
        // Safety fallback if upstream workbench ever emitted raw loopback port 45257
        out = out.replace("http://127.0.0.1:45257", relayOrigin)
        out = out.replace("ws://127.0.0.1:45257", relayWsOrigin)

        if (bootInjectSnippet.isNotEmpty()) {
            val headIdx = out.indexOf("<head>", ignoreCase = true)
            out = if (headIdx >= 0) {
                val at = headIdx + "<head>".length
                out.substring(0, at) + "\n" + bootInjectSnippet + out.substring(at)
            } else {
                bootInjectSnippet + out
            }
        }
        return out
    }

    private fun rewriteHeaderValue(
        lowerName: String,
        value: String,
        target: RemoteDesktopManager.DirectRemoteTarget,
        relayOrigin: String,
        relayWsOrigin: String,
    ): String {
        return when (lowerName) {
            "location" -> {
                if (value.startsWith(target.origin)) {
                    relayOrigin + value.substring(target.origin.length)
                } else {
                    value
                }
            }
            "content-security-policy" -> {
                value.replace(target.origin, relayOrigin)
                    .replace(target.wsOrigin(), relayWsOrigin)
            }
            else -> value
        }
    }

    private data class RawProbeResp(
        val statusCode: Int,
        val body: String,
        val error: String,
    )

    private fun probePath(
        target: RemoteDesktopManager.DirectRemoteTarget,
        path: String,
        timeoutMs: Int,
    ): RawProbeResp {
        var sock: Socket? = null
        return try {
            sock = openUpstreamSocket(target, timeoutMs, timeoutMs)
            val out = sock.getOutputStream()
            val req = "GET $path HTTP/1.1\r\n" +
                "Host: ${target.hostHeader()}\r\n" +
                "$HEADER_REMOTE_TOKEN: ${target.token}\r\n" +
                "$HEADER_CLIENT_TYPE: $CLIENT_TYPE_ANDROID_DIRECT\r\n" +
                "Accept: application/json\r\n" +
                "Accept-Encoding: identity\r\n" +
                "Connection: close\r\n\r\n"
            out.write(req.toByteArray(StandardCharsets.US_ASCII))
            out.flush()

            val input = BufferedInputStream(sock.getInputStream(), 8 * 1024)
            val head = readUpstreamHead(input)
                ?: return RawProbeResp(0, "", "Empty response from ${target.origin}")
            val isChunked = (head.firstHeader("transfer-encoding") ?: "")
                .lowercase(Locale.US)
                .contains("chunked")
            val contentLength = head.firstHeader("content-length")?.trim()?.toLongOrNull() ?: -1L
            val bytes = readBoundedResponseBody(input, isChunked, contentLength, MAX_PROBE_BODY_BYTES)
            RawProbeResp(head.statusCode, String(bytes, StandardCharsets.UTF_8), "")
        } catch (e: IOException) {
            RawProbeResp(0, "", "Cannot reach ${target.origin}: ${e.message ?: e.javaClass.simpleName}")
        } finally {
            closeQuietly(sock)
        }
    }

    private fun parseInfoProbe(
        target: RemoteDesktopManager.DirectRemoteTarget,
        body: String,
    ): ProbeResult {
        return try {
            val obj = JSONObject(body.ifBlank { "{}" })
            val ok = obj.optBoolean("ok", true)
            val name = obj.optString("name", "").trim().ifEmpty { target.defaultName }
            val version = obj.optString("version", "").trim()
            val authMode = obj.optString("authMode", "").trim()
            ProbeResult(
                online = ok,
                tokenExpired = false,
                name = name,
                version = version,
                authMode = authMode,
                error = if (ok) "" else obj.optString("error", "Desktop reported not ready"),
            )
        } catch (_: Throwable) {
            ProbeResult(
                online = true,
                tokenExpired = false,
                name = target.defaultName,
                version = "",
                authMode = "",
                error = "",
            )
        }
    }

    @Throws(IOException::class)
    internal fun openUpstreamSocket(
        target: RemoteDesktopManager.DirectRemoteTarget,
        connectTimeoutMs: Int,
        readTimeoutMs: Int,
    ): Socket {
        val rawHost = target.socketHost()
        val rawSock = Socket()
        rawSock.tcpNoDelay = true
        rawSock.connect(InetSocketAddress(rawHost, target.port), connectTimeoutMs)
        try {
            TcpKeepAlive.configure(rawSock)
        } catch (_: Throwable) {
        }
        rawSock.soTimeout = readTimeoutMs

        if (target.scheme != "https") {
            return rawSock
        }

        val sslFactory = SSLSocketFactory.getDefault() as SSLSocketFactory
        val ssl = try {
            sslFactory.createSocket(rawSock, rawHost, target.port, true) as SSLSocket
        } catch (e: IOException) {
            closeQuietly(rawSock)
            throw e
        }
        try {
            ssl.soTimeout = readTimeoutMs
            try {
                val params = ssl.sslParameters
                if (!isIpLiteral(rawHost)) {
                    params.serverNames = listOf(SNIHostName(rawHost))
                }
                params.endpointIdentificationAlgorithm = "HTTPS"
                ssl.sslParameters = params
            } catch (_: Throwable) {
                // Fallback to explicit HostnameVerifier check below
            }
            ssl.startHandshake()
            val hv = HttpsURLConnection.getDefaultHostnameVerifier()
            if (!hv.verify(rawHost, ssl.session)) {
                throw SSLPeerUnverifiedException("TLS hostname verification failed for $rawHost")
            }
            return ssl
        } catch (e: Throwable) {
            closeQuietly(ssl)
            closeQuietly(rawSock)
            if (e is IOException) throw e
            throw IOException("TLS handshake failed: ${e.message}", e)
        }
    }

    private fun isIpLiteral(host: String): Boolean {
        if (host.contains(':')) return true
        val parts = host.split('.')
        if (parts.size != 4) return false
        return parts.all { p -> p.isNotEmpty() && p.all { it in '0'..'9' } && (p.toIntOrNull() ?: -1) in 0..255 }
    }

    private class PayloadTooLargeException(msg: String) : IOException(msg)

    @Throws(IOException::class)
    private fun readClientRequestBody(
        input: BufferedInputStream,
        headers: Map<String, String>,
    ): ByteArray {
        val te = headers["transfer-encoding"]?.lowercase(Locale.US) ?: ""
        if (te.contains("chunked")) {
            return readChunkedStream(input, MAX_REQUEST_BODY_BYTES)
        }
        val clRaw = headers["content-length"]?.trim()
        if (clRaw.isNullOrEmpty()) {
            return ByteArray(0)
        }
        val cl = clRaw.toLongOrNull() ?: throw IOException("Invalid Content-Length")
        if (cl < 0) throw IOException("Negative Content-Length")
        if (cl > MAX_REQUEST_BODY_BYTES) {
            throw PayloadTooLargeException("Request body exceeds ${MAX_REQUEST_BODY_BYTES / (1024 * 1024)} MiB limit")
        }
        val len = cl.toInt()
        if (len == 0) return ByteArray(0)
        val out = ByteArray(len)
        var offset = 0
        while (offset < len) {
            val n = input.read(out, offset, len - offset)
            if (n == -1) throw IOException("Unexpected EOF reading request body")
            offset += n
        }
        return out
    }

    @Throws(IOException::class)
    private fun readBoundedResponseBody(
        input: BufferedInputStream,
        isChunked: Boolean,
        contentLength: Long,
        maxBytes: Int,
    ): ByteArray {
        if (isChunked) {
            return readChunkedStream(input, maxBytes)
        }
        val bos = ByteArrayOutputStream()
        val buf = ByteArray(8 * 1024)
        var total = 0
        if (contentLength >= 0) {
            var remaining = contentLength
            while (remaining > 0) {
                val toRead = minOf(buf.size.toLong(), remaining).toInt()
                val n = input.read(buf, 0, toRead)
                if (n == -1) break
                total += n
                if (total > maxBytes) throw IOException("Response body exceeded $maxBytes bytes")
                bos.write(buf, 0, n)
                remaining -= n.toLong()
            }
        } else {
            var n: Int
            while (input.read(buf).also { n = it } != -1) {
                total += n
                if (total > maxBytes) throw IOException("Response body exceeded $maxBytes bytes")
                bos.write(buf, 0, n)
            }
        }
        return bos.toByteArray()
    }

    @Throws(IOException::class)
    private fun readChunkedStream(input: BufferedInputStream, maxBytes: Int): ByteArray {
        val bos = ByteArrayOutputStream()
        var total = 0
        var emptyLines = 0
        val buf = ByteArray(16 * 1024)
        while (true) {
            val sizeLine = readAsciiLine(input) ?: break
            val semi = sizeLine.indexOf(';')
            val hexPart = (if (semi >= 0) sizeLine.substring(0, semi) else sizeLine).trim()
            if (hexPart.isEmpty()) {
                if (++emptyLines > 8) throw IOException("Too many blank lines in chunked stream")
                continue
            }
            emptyLines = 0
            val chunkSize = hexPart.toIntOrNull(16) ?: throw IOException("Invalid chunk size: $hexPart")
            if (chunkSize < 0) {
                throw IOException("Negative chunk size: $chunkSize")
            }
            if (chunkSize == 0) {
                // Consume trailer headers until blank line (bounded)
                var trailers = 0
                while (true) {
                    val tr = readAsciiLine(input) ?: break
                    if (tr.isEmpty()) break
                    if (++trailers > 64) throw IOException("Too many chunked trailers")
                }
                break
            }
            if (chunkSize > maxBytes - total) {
                throw PayloadTooLargeException("Chunked payload exceeded $maxBytes bytes")
            }
            var rem = chunkSize
            while (rem > 0) {
                val n = input.read(buf, 0, minOf(buf.size, rem))
                if (n == -1) throw IOException("Unexpected EOF inside chunk")
                bos.write(buf, 0, n)
                rem -= n
                total += n
            }
            // Consume trailing CRLF after chunk payload
            readAsciiLine(input)
        }
        return bos.toByteArray()
    }

    @Throws(IOException::class)
    private fun readUpstreamHead(input: InputStream): UpstreamHead? {
        val statusLine = readAsciiLine(input) ?: return null
        val parts = statusLine.split(" ", limit = 3)
        val statusCode = if (parts.size >= 2) (parts[1].toIntOrNull() ?: 502) else 502
        val headers = ArrayList<Pair<String, String>>(16)
        var count = 0
        while (true) {
            val line = readAsciiLine(input) ?: break
            if (line.isEmpty()) break
            count++
            if (count > 200) throw IOException("Too many upstream response headers")
            val colon = line.indexOf(':')
            if (colon > 0) {
                headers.add(line.substring(0, colon).trim() to line.substring(colon + 1).trim())
            }
        }
        return UpstreamHead(statusLine, statusCode, headers)
    }

    @Throws(IOException::class)
    private fun readAsciiLine(inStream: InputStream): String? {
        val bos = ByteArrayOutputStream(128)
        var b: Int
        while (inStream.read().also { b = it } != -1) {
            if (b == '\n'.code) break
            if (b != '\r'.code) {
                bos.write(b)
                if (bos.size() > 16_384) {
                    throw IOException("HTTP header line too long")
                }
            }
        }
        if (b == -1 && bos.size() == 0) return null
        return String(bos.toByteArray(), StandardCharsets.US_ASCII)
    }

    private fun stripInternalBootParams(rawTarget: String): String {
        val qIdx = rawTarget.indexOf('?')
        if (qIdx < 0) return rawTarget
        val path = rawTarget.substring(0, qIdx)
        val query = rawTarget.substring(qIdx + 1)
        val kept = query.split('&').filter { pair ->
            val key = pair.substringBefore('=')
            key.isNotEmpty() && key != "boot" && key != "target"
        }
        return if (kept.isEmpty()) path else "$path?${kept.joinToString("&")}"
    }

    private fun methodNeedsContentLength(method: String): Boolean {
        val m = method.uppercase(Locale.US)
        return m == "POST" || m == "PUT" || m == "PATCH"
    }

    private fun sanitizeHeaderValue(v: String): String =
        v.replace("\r", "").replace("\n", "")

    @Throws(IOException::class)
    private fun writeErrorHttp(out: OutputStream, code: Int, reason: String, message: String) {
        val body = JSONObject().apply {
            put("ok", false)
            put("error", message)
        }.toString().toByteArray(StandardCharsets.UTF_8)
        val head = "HTTP/1.1 $code $reason\r\n" +
            "Content-Type: application/json; charset=UTF-8\r\n" +
            "Cache-Control: no-store\r\n" +
            "Content-Length: ${body.size}\r\n" +
            "Connection: close\r\n\r\n"
        out.write(head.toByteArray(StandardCharsets.US_ASCII))
        out.write(body)
        out.flush()
    }

    private fun closeQuietly(s: Socket?) {
        if (s == null) return
        try {
            s.close()
        } catch (_: Throwable) {
        }
    }
}

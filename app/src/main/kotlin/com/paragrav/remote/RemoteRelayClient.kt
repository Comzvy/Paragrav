package com.paragrav.remote

import com.paragrav.net.TcpKeepAlive
import com.paragrav.runtime.RuntimeConfig
import org.json.JSONArray
import org.json.JSONObject
import java.io.ByteArrayOutputStream
import java.io.IOException
import java.io.InputStream
import java.net.HttpURLConnection
import java.net.InetAddress
import java.net.Socket
import java.net.URL
import java.nio.charset.StandardCharsets
import java.util.Locale
import java.util.concurrent.Callable
import java.util.concurrent.Future
import java.util.concurrent.LinkedBlockingQueue
import java.util.concurrent.ThreadPoolExecutor
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicBoolean
import javax.net.ssl.HttpsURLConnection
import javax.net.ssl.SSLSocketFactory

/**
 * Client for the Paragrav / CloudCode Remote Control Relay API:
 *   - POST /\$rpc/devtools_jetski_boq_api_proto.ApiService/ListInstances
 *   - POST /\$rpc/devtools_jetski_boq_api_proto.ApiService/ProxyCommand
 *   - POST /\$rpc/devtools_jetski_boq_api_proto.ApiService/StreamProxyCommand?alt=sse
 *
 * Uses OAuth Bearer tokens from [RemoteAuthClient] and falls back
 * cleanly from daily-cloudcode-pa.googleapis.com to cloudcode-pa.googleapis.com.
 */
class RemoteRelayClient(
    private val tokenSource: TokenSource,
    baseUrls: Array<String>?,
    userAgent: String?,
) {

    /**
     * Delegating SSLSocketFactory that enables `SO_KEEPALIVE` and tunes Linux kernel
     * keepalive probes ([TcpKeepAlive]) on every relay HTTPS socket so half-open
     * streaming connections fail promptly instead of hanging indefinitely.
     */
    internal class KeepAliveSSLSocketFactory(
        private val delegate: SSLSocketFactory,
    ) : SSLSocketFactory() {

        private fun configureAndReturn(s: Socket): Socket {
            TcpKeepAlive.configure(s)
            return s
        }

        override fun getDefaultCipherSuites(): Array<String> = delegate.defaultCipherSuites

        override fun getSupportedCipherSuites(): Array<String> = delegate.supportedCipherSuites

        @Throws(IOException::class)
        override fun createSocket(): Socket = configureAndReturn(delegate.createSocket())

        @Throws(IOException::class)
        override fun createSocket(s: Socket?, host: String?, port: Int, autoClose: Boolean): Socket {
            val tuned = s != null && TcpKeepAlive.configure(s)
            val ssl = delegate.createSocket(s, host, port, autoClose)
            if (!tuned) {
                configureAndReturn(ssl)
            } else {
                try {
                    ssl.keepAlive = true
                } catch (_: Exception) {
                }
            }
            return ssl
        }

        @Throws(IOException::class)
        override fun createSocket(host: String?, port: Int): Socket =
            configureAndReturn(delegate.createSocket(host, port))

        @Throws(IOException::class)
        override fun createSocket(
            host: String?,
            port: Int,
            localHost: InetAddress?,
            localPort: Int,
        ): Socket = configureAndReturn(delegate.createSocket(host, port, localHost, localPort))

        @Throws(IOException::class)
        override fun createSocket(host: InetAddress?, port: Int): Socket =
            configureAndReturn(delegate.createSocket(host, port))

        @Throws(IOException::class)
        override fun createSocket(
            address: InetAddress?,
            port: Int,
            localAddress: InetAddress?,
            localPort: Int,
        ): Socket = configureAndReturn(delegate.createSocket(address, port, localAddress, localPort))
    }

    interface TokenSource {
        @Throws(RemoteAuthClient.AuthRequiredException::class, IOException::class)
        fun getAccessToken(forceRefresh: Boolean): String

        fun getSelfInstanceId(): String

        fun invalidate()

        fun hasLocalAuthSession(): Boolean = true
    }

    class CancelHandle {
        private val cancelled = AtomicBoolean(false)

        @Volatile
        private var activeConn: HttpURLConnection? = null

        fun isCancelled(): Boolean = cancelled.get()

        internal fun attach(conn: HttpURLConnection?) {
            this.activeConn = conn
            if (cancelled.get() && conn != null) {
                try {
                    conn.disconnect()
                } catch (_: Throwable) {
                }
            }
        }

        fun cancel() {
            cancelled.set(true)
            val c = activeConn
            if (c != null) {
                try {
                    c.disconnect()
                } catch (_: Throwable) {
                }
            }
        }
    }

    class UnaryResult private constructor(
        @JvmField val ok: Boolean,
        @JvmField val status: Int,
        @JvmField val canonicalCode: Int,
        @JvmField val errorText: String?,
        payload: ByteArray?,
        headers: Map<String, String>?,
    ) {
        @JvmField
        val payload: ByteArray = payload ?: ByteArray(0)

        @JvmField
        val headers: Map<String, String> = headers ?: HashMap()

        companion object {
            @JvmStatic
            fun success(payload: ByteArray?, headers: Map<String, String>?): UnaryResult =
                UnaryResult(true, 200, 0, null, payload, headers)

            @JvmStatic
            fun error(status: Int, canonicalCode: Int, errorText: String?): UnaryResult =
                UnaryResult(false, status, canonicalCode, errorText, null, null)
        }
    }

    interface StreamListener {
        @Throws(IOException::class)
        fun onChunk(payload: ByteArray, headers: Map<String, String>)

        @Throws(IOException::class)
        fun onDone()

        @Throws(IOException::class)
        fun onError(status: Int, canonicalCode: Int, errorText: String?)
    }

    class ReachabilityResult(
        @JvmField val reachable: Boolean,
        @JvmField val offline: Boolean,
        @JvmField val authRequired: Boolean,
        status: String?,
        resolvedName: String?,
        error: String?,
    ) {
        @JvmField val status: String = status ?: "unknown"
        @JvmField val resolvedName: String = resolvedName ?: ""
        @JvmField val error: String = error ?: ""
    }

    private class RawHttpResponse(
        val status: Int,
        val body: String?,
    )

    private class ErrorInfo(
        val message: String,
        val canonicalCode: Int,
    )

    private val baseUrls: Array<String> =
        if (baseUrls != null && baseUrls.isNotEmpty()) baseUrls else DEFAULT_BASE_URLS
    private val userAgent: String =
        if (!userAgent.isNullOrEmpty()) userAgent else "Paragrav/${RuntimeConfig.CORE_VERSION}"

    @Volatile
    private var preferredBaseIdx: Int = 0

    constructor(authClient: RemoteAuthClient) : this(
        object : TokenSource {
            @Throws(RemoteAuthClient.AuthRequiredException::class, IOException::class)
            override fun getAccessToken(forceRefresh: Boolean): String =
                authClient.getAccessToken(forceRefresh)

            override fun getSelfInstanceId(): String = authClient.getSelfInstanceId()

            override fun invalidate() {
                authClient.invalidate()
            }

            override fun hasLocalAuthSession(): Boolean = authClient.hasLocalAuthSession()
        },
        DEFAULT_BASE_URLS,
        "Paragrav/${RuntimeConfig.CORE_VERSION}",
    )

    fun listInstances(): JSONObject {
        val out = JSONObject()
        return try {
            val token = tokenSource.getAccessToken(false)
            val res = postWithFallbackAndAuthRetry(
                PATH_LIST_INSTANCES, "{}", token, UNARY_READ_TIMEOUT_MS
            )
            if (res.status == 401) {
                val hasSession = tokenSource.hasLocalAuthSession()
                out.put("ok", false)
                out.put("status", 401)
                out.put("authRequired", !hasSession)
                out.put(
                    "error",
                    if (hasSession) {
                        "Google session token was rejected by the Remote Control relay (HTTP 401). Tap Refresh or re-sign in if this persists."
                    } else {
                        "Sign in with Google in Paragrav Android first to use Remote Desktop."
                    },
                )
                out.put("instances", JSONArray())
                return out
            }
            if (res.status !in 200..299) {
                val err = parseGoogleError(res.status, res.body)
                out.put("ok", false)
                out.put("status", res.status)
                out.put("error", err.message)
                out.put("instances", JSONArray())
                return out
            }

            val selfId = tokenSource.getSelfInstanceId()
            val parsed = JSONObject(if (!res.body.isNullOrEmpty()) res.body else "{}")
            val rawList = parsed.optJSONArray("instances")
            val filtered = JSONArray()
            val liveProbeCandidates = ArrayList<JSONObject>()
            if (rawList != null) {
                for (i in 0 until rawList.length()) {
                    val inst = rawList.optJSONObject(i) ?: continue
                    val uuid = inst.optString("uuid", "").trim()
                    if (uuid.isEmpty()) continue
                    if (selfId.isNotEmpty() && selfId == uuid) {
                        continue // Exclude this Android device itself
                    }
                    val meta = inst.optJSONObject("metadata")
                    if (!isCompatibleDesktopInstance(inst, meta)) {
                        continue
                    }
                    var name = meta?.optString("name", "")?.trim() ?: ""
                    if (name.isEmpty()) {
                        val shortId = if (uuid.length > 8) uuid.substring(0, 8) else uuid
                        name = "Desktop ($shortId)"
                    }
                    val version = meta?.optString("version", "") ?: ""
                    val rawStatus = inst.optString("status", "")
                    val normalizedStatus = normalizeInstanceStatus(rawStatus)
                    val lastUpdated = inst.optString(
                        "statusLastUpdatedAt",
                        inst.optString("status_last_updated_at", ""),
                    )

                    val item = JSONObject()
                    item.put("uuid", uuid)
                    item.put("name", name)
                    item.put("version", version)
                    item.put("status", normalizedStatus)
                    item.put("rawStatus", rawStatus)
                    item.put("statusLastUpdatedAt", lastUpdated)
                    item.put("supportsChunking", meta != null && meta.optBoolean("supportsChunking", false))
                    filtered.put(item)
                    if ("online" == normalizedStatus || "idle" == normalizedStatus) {
                        liveProbeCandidates.add(item)
                    }
                }
            }

            // Active live ping so Refresh immediately detects a Desktop whose internet just dropped
            // without waiting for server-side heartbeat expiry.
            if (liveProbeCandidates.isNotEmpty()) {
                probeLiveCandidates(liveProbeCandidates)
            }

            out.put("ok", true)
            out.put("instances", filtered)
            out
        } catch (e: RemoteAuthClient.AuthRequiredException) {
            try {
                out.put("ok", false)
                out.put("authRequired", true)
                out.put("error", e.message)
                out.put("instances", JSONArray())
            } catch (_: Throwable) {
            }
            out
        } catch (t: Throwable) {
            try {
                out.put("ok", false)
                out.put("error", t.message ?: t.javaClass.simpleName)
                out.put("instances", JSONArray())
            } catch (_: Throwable) {
            }
            out
        }
    }

    private fun probeLiveCandidates(candidates: List<JSONObject>) {
        val futures = ArrayList<Future<Boolean>>(candidates.size)
        try {
            for (item in candidates) {
                val uuid = item.optString("uuid", "")
                futures.add(
                    PROBE_EXECUTOR.submit(
                        Callable { isInstanceRespondingLive(uuid) },
                    ),
                )
            }
            val deadlineMs = System.currentTimeMillis() + 5000L
            for (i in candidates.indices) {
                var alive = false
                try {
                    val rem = maxOf(50L, deadlineMs - System.currentTimeMillis())
                    alive = futures[i].get(rem, TimeUnit.MILLISECONDS)
                } catch (_: Throwable) {
                    alive = false
                }
                if (!alive) {
                    try {
                        candidates[i].put("status", "offline")
                    } catch (_: Throwable) {
                    }
                }
            }
        } finally {
            for (f in futures) {
                if (!f.isDone) {
                    f.cancel(true)
                }
            }
        }
    }

    private fun isInstanceRespondingLive(uuid: String): Boolean {
        val res = proxyCommandWithTimeout(
            uuid,
            "/exa.language_server_pb.LanguageServerService/GetRemoteControlInfo",
            null,
            "{}".toByteArray(StandardCharsets.UTF_8),
            4000,
        )
        if (res.ok) {
            return true
        }
        return res.status != 404
            && res.status != 408
            && res.status != 502
            && res.status != 503
            && res.status != 504
            && res.canonicalCode != 4
            && res.canonicalCode != 5
            && res.canonicalCode != 14
    }

    /**
     * Pre-flight reachability check before opening the Remote Desktop WebView.
     * Prevents transitioning to a blank WebView when the target Desktop is offline
     * or unreachable, and resolves the Desktop's real hostname when available.
     */
    fun checkInstanceReachable(targetUuid: String?): ReachabilityResult {
        if (targetUuid == null || targetUuid.trim().isEmpty()) {
            return ReachabilityResult(false, true, false, "offline", "", "Invalid Desktop ID.")
        }
        val uuid = targetUuid.trim()
        val list = listInstances()
        if (list.optBoolean("authRequired", false)) {
            return ReachabilityResult(
                false, false, true, "unknown", "",
                list.optString("error", "Sign in with Google in Paragrav Android first."),
            )
        }
        if (list.optBoolean("ok", false)) {
            val arr = list.optJSONArray("instances")
            if (arr != null) {
                for (i in 0 until arr.length()) {
                    val item = arr.optJSONObject(i) ?: continue
                    if (uuid == item.optString("uuid", "").trim()) {
                        val st = item.optString("status", "unknown")
                        val nm = item.optString("name", "")
                        if ("online" == st || "idle" == st) {
                            return ReachabilityResult(true, false, false, st, nm, "")
                        }
                        return ReachabilityResult(
                            false, true, false, "offline", nm,
                            "Desktop \"${nm.ifEmpty { uuid }}\" is offline. Open Paragrav on your Desktop and enable Remote Control.",
                        )
                    }
                }
            }
            return ReachabilityResult(
                false, true, false, "offline", "",
                "Desktop not found or offline. Make sure Desktop is signed in with the same Google account and Remote Control is enabled.",
            )
        }
        return ReachabilityResult(
            false, true, false, "unknown", "",
            list.optString("error", "Failed to reach Remote Desktop server."),
        )
    }

    fun proxyCommand(
        targetUuid: String?,
        rpcPath: String?,
        reqHeaders: Map<String, String>?,
        reqBody: ByteArray?,
    ): UnaryResult = proxyCommandWithTimeout(targetUuid, rpcPath, reqHeaders, reqBody, UNARY_READ_TIMEOUT_MS)

    internal fun proxyCommandWithTimeout(
        targetUuid: String?,
        rpcPath: String?,
        reqHeaders: Map<String, String>?,
        reqBody: ByteArray?,
        readTimeoutMs: Int,
    ): UnaryResult {
        if (targetUuid == null || targetUuid.trim().isEmpty()) {
            return UnaryResult.error(400, 3, "Missing targetInstanceUuid")
        }
        if (rpcPath == null || rpcPath.trim().isEmpty()) {
            return UnaryResult.error(400, 3, "Missing rpcPath")
        }
        return try {
            val token = tokenSource.getAccessToken(false)
            val payloadJson = buildProxyRequestJson(targetUuid.trim(), rpcPath.trim(), reqHeaders, reqBody, false)
            val res = postWithFallbackAndAuthRetry(PATH_PROXY_COMMAND, payloadJson, token, readTimeoutMs)
            if (res.status !in 200..299) {
                val err = parseGoogleError(res.status, res.body)
                return UnaryResult.error(res.status, err.canonicalCode, err.message)
            }

            val obj = JSONObject(if (!res.body.isNullOrEmpty()) res.body else "{}")
            val payloadB64 = obj.optString("payload", "")
            val decoded = RelayCodec.base64Decode(payloadB64)
            val respHeaders = jsonToHeaderMap(obj.optJSONObject("headers"))

            // Check if Desktop language_server returned a non-2xx ConnectRPC unary error inside headers
            val upstreamErrStatus = RelayCodec.extractUpstreamErrorStatus(respHeaders)
            if (upstreamErrStatus != null) {
                val code = upstreamErrStatus.toIntOrNull() ?: 500
                val err = parseConnectOrRawError(code, decoded)
                return UnaryResult.error(code, err.canonicalCode, err.message)
            }
            UnaryResult.success(decoded, respHeaders)
        } catch (e: RemoteAuthClient.AuthRequiredException) {
            UnaryResult.error(401, 16, e.message)
        } catch (t: Throwable) {
            UnaryResult.error(503, 14, t.message ?: t.javaClass.simpleName)
        }
    }

    fun streamProxyCommand(
        targetUuid: String?,
        rpcPath: String?,
        reqHeaders: Map<String, String>?,
        reqBody: ByteArray?,
        listener: StreamListener?,
        cancelHandle: CancelHandle?,
    ) {
        val handle = cancelHandle ?: CancelHandle()
        if (targetUuid == null || targetUuid.trim().isEmpty()) {
            safeOnError(listener, 400, 3, "Missing targetInstanceUuid")
            return
        }
        if (rpcPath == null || rpcPath.trim().isEmpty()) {
            safeOnError(listener, 400, 3, "Missing rpcPath")
            return
        }
        try {
            var token = tokenSource.getAccessToken(false)
            val reqJson = buildProxyRequestJson(targetUuid.trim(), rpcPath.trim(), reqHeaders, reqBody, true)
            val reqBytes = reqJson.toByteArray(StandardCharsets.UTF_8)

            var retriedAuth = false
            val responseCommitted = AtomicBoolean(false)
            val startIdx = preferredBaseIdx
            var attempt = 0
            while (attempt < baseUrls.size) {
                if (handle.isCancelled()) {
                    return
                }
                val idx = (startIdx + attempt) % baseUrls.size
                val fullUrl = baseUrls[idx] + PATH_STREAM_PROXY_COMMAND

                var conn: HttpURLConnection? = null
                try {
                    conn = openPost(fullUrl, token, reqBytes, STREAM_READ_TIMEOUT_MS, true, handle)
                    val status = conn.responseCode
                    if (status == 401 && !retriedAuth) {
                        retriedAuth = true
                        conn.disconnect()
                        tokenSource.invalidate()
                        token = tokenSource.getAccessToken(true)
                        // Retry same host with refreshed token (do not increment attempt)
                        continue
                    }
                    if ((status == 401 || status == 404) && attempt + 1 < baseUrls.size) {
                        conn.disconnect()
                        attempt++
                        continue
                    }
                    if (status !in 200..299) {
                        val errBody = readStreamUtf8(conn.errorStream)
                        val err = parseGoogleError(status, errBody)
                        safeOnError(listener, status, err.canonicalCode, err.message)
                        return
                    }

                    preferredBaseIdx = idx
                    val contentType = conn.contentType
                    val isSse = contentType != null &&
                        contentType.lowercase(Locale.US).contains("text/event-stream")
                    val chunkHandler = RelayCodec.ChunkHandler { json ->
                        if (handle.isCancelled()) {
                            return@ChunkHandler
                        }
                        try {
                            val obj = JSONObject(json)
                            if (obj.has("error") && obj.optJSONObject("error") != null) {
                                val err = parseGoogleError(500, json)
                                responseCommitted.set(true)
                                try {
                                    listener?.onError(500, err.canonicalCode, err.message)
                                } finally {
                                    handle.cancel()
                                }
                                return@ChunkHandler
                            }
                            val payloadB64 = obj.optString("payload", "")
                            val chunk = RelayCodec.base64Decode(payloadB64)
                            val headers = jsonToHeaderMap(obj.optJSONObject("headers"))
                            val upstreamErrStatus = RelayCodec.extractUpstreamErrorStatus(headers)
                            if (upstreamErrStatus != null) {
                                val code = upstreamErrStatus.toIntOrNull() ?: 500
                                val err = parseConnectOrRawError(code, chunk)
                                responseCommitted.set(true)
                                try {
                                    listener?.onError(code, err.canonicalCode, err.message)
                                } finally {
                                    handle.cancel()
                                }
                                return@ChunkHandler
                            }
                            if (chunk.isNotEmpty() || headers.isNotEmpty()) {
                                responseCommitted.set(true)
                                listener?.onChunk(chunk, headers)
                            }
                        } catch (ioe: IOException) {
                            throw ioe
                        } catch (_: Exception) {
                        }
                    }

                    conn.inputStream.use { input ->
                        if (isSse) {
                            RelayCodec.parseSseStream(input, chunkHandler)
                        } else {
                            RelayCodec.parseJsonArrayStream(input, chunkHandler)
                        }
                    }
                    if (!handle.isCancelled()) {
                        responseCommitted.set(true)
                        listener?.onDone()
                    }
                    return
                } catch (ioe: IOException) {
                    if (handle.isCancelled()) {
                        return
                    }
                    // Never retry another relay host after response headers/chunks have been
                    // flushed to the listener, or already-delivered chunks would be duplicated.
                    if (!responseCommitted.get() && attempt + 1 < baseUrls.size) {
                        attempt++
                        continue
                    }
                    safeOnError(listener, 503, 14, ioe.message ?: "Stream connection lost")
                    return
                } finally {
                    if (conn != null) {
                        try {
                            conn.disconnect()
                        } catch (_: Throwable) {
                        }
                    }
                }
            }
        } catch (e: RemoteAuthClient.AuthRequiredException) {
            safeOnError(listener, 401, 16, e.message)
        } catch (t: Throwable) {
            if (!handle.isCancelled()) {
                safeOnError(listener, 503, 14, t.message ?: t.javaClass.simpleName)
            }
        }
    }

    @Throws(RemoteAuthClient.AuthRequiredException::class, IOException::class)
    private fun postWithFallbackAndAuthRetry(
        path: String,
        jsonBody: String,
        initialToken: String,
        readTimeoutMs: Int,
    ): RawHttpResponse {
        val reqBytes = jsonBody.toByteArray(StandardCharsets.UTF_8)
        var token = initialToken
        var retriedAuth = false
        var lastIo: IOException? = null
        val startIdx = preferredBaseIdx

        var attempt = 0
        while (attempt < baseUrls.size) {
            val idx = (startIdx + attempt) % baseUrls.size
            val fullUrl = baseUrls[idx] + path
            var conn: HttpURLConnection? = null
            try {
                conn = openPost(fullUrl, token, reqBytes, readTimeoutMs, false)
                val status = conn.responseCode
                val input = if (status in 200..399) conn.inputStream else conn.errorStream
                val body = readStreamUtf8(input)

                if (status == 401 && !retriedAuth) {
                    retriedAuth = true
                    tokenSource.invalidate()
                    token = tokenSource.getAccessToken(true)
                    // Retry same host with refreshed token
                    continue
                }
                if ((status == 401 || status == 404) && attempt + 1 < baseUrls.size) {
                    attempt++
                    continue
                }
                if (status in 200..299) {
                    preferredBaseIdx = idx
                }
                return RawHttpResponse(status, body)
            } catch (ioe: IOException) {
                lastIo = ioe
                attempt++
            } finally {
                if (conn != null) {
                    try {
                        conn.disconnect()
                    } catch (_: Throwable) {
                    }
                }
            }
        }
        throw lastIo ?: IOException("Relay request failed")
    }

    @Throws(IOException::class)
    private fun openPost(
        fullUrl: String,
        token: String,
        reqBytes: ByteArray,
        readTimeoutMs: Int,
        sse: Boolean,
        cancelHandle: CancelHandle? = null,
    ): HttpURLConnection {
        val conn = URL(fullUrl).openConnection() as HttpURLConnection
        try {
            if (conn is HttpsURLConnection) {
                conn.sslSocketFactory = getKeepAliveSslFactory()
            }
            conn.requestMethod = "POST"
            val connTimeout = if (readTimeoutMs > 0) minOf(CONNECT_TIMEOUT_MS, readTimeoutMs) else CONNECT_TIMEOUT_MS
            conn.connectTimeout = connTimeout
            conn.readTimeout = readTimeoutMs
            conn.useCaches = false
            conn.doOutput = true
            conn.setRequestProperty("Authorization", "Bearer $token")
            conn.setRequestProperty("Content-Type", "application/json; charset=UTF-8")
            conn.setRequestProperty("Cache-Control", "no-cache, no-store")
            if (sse) {
                conn.setRequestProperty("Accept", "text/event-stream")
            }
            conn.setRequestProperty("User-Agent", userAgent)
            conn.setFixedLengthStreamingMode(reqBytes.size)
            cancelHandle?.attach(conn)
            if (cancelHandle?.isCancelled() == true) {
                throw IOException("Relay request cancelled")
            }
            conn.outputStream.use { os ->
                os.write(reqBytes)
                os.flush()
            }
            return conn
        } catch (t: Throwable) {
            try {
                conn.disconnect()
            } catch (_: Throwable) {
            }
            if (t is IOException) throw t
            throw IOException(t.message ?: t.javaClass.simpleName, t)
        }
    }

    companion object {
        @JvmField
        val DEFAULT_BASE_URLS: Array<String> = arrayOf(
            "https://daily-cloudcode-pa.googleapis.com",
            "https://cloudcode-pa.googleapis.com",
            // Upstream Remote Control relay fallback host
            "https://antigravity.google.com",
        )

        /**
         * Accepts both Paragrav Desktop and upstream Antigravity Desktop remote instances
         * (as well as unlabeled standard desktop instances), while excluding explicitly
         * mobile/Android self-peer metadata labels.
         */
        @JvmStatic
        internal fun isCompatibleDesktopInstance(inst: JSONObject, meta: JSONObject?): Boolean {
            val rawProduct = (
                meta?.optString("productName", "")?.ifBlank { null }
                    ?: meta?.optString("appName", "")?.ifBlank { null }
                    ?: meta?.optString("ideType", "")?.ifBlank { null }
                    ?: inst.optString("productName", "")
                ).trim().lowercase(Locale.US)
            if (rawProduct.isEmpty()) {
                return true
            }
            if (rawProduct.contains("android")) {
                return false
            }
            return rawProduct.contains("paragrav") ||
                rawProduct.contains("antigravity") ||
                rawProduct.contains("desktop") ||
                rawProduct.contains("jetski")
        }

        private const val PATH_LIST_INSTANCES =
            "/\$rpc/devtools_jetski_boq_api_proto.ApiService/ListInstances"
        private const val PATH_PROXY_COMMAND =
            "/\$rpc/devtools_jetski_boq_api_proto.ApiService/ProxyCommand"
        private const val PATH_STREAM_PROXY_COMMAND =
            "/\$rpc/devtools_jetski_boq_api_proto.ApiService/StreamProxyCommand?alt=sse"

        private const val CONNECT_TIMEOUT_MS = 12_000
        private const val UNARY_READ_TIMEOUT_MS = 60_000

        /** 5-minute per-read idle timeout for SSE streams (paired with kernel TCP keepalive probes). */
        internal const val STREAM_READ_TIMEOUT_MS: Int = 300_000

        @Volatile
        private var keepAliveSslFactory: SSLSocketFactory? = null

        private val PROBE_EXECUTOR: ThreadPoolExecutor = ThreadPoolExecutor(
            5,
            5,
            30L,
            TimeUnit.SECONDS,
            LinkedBlockingQueue(),
            RelayCodec.namedDaemonFactory("AgyRemoteProbe"),
        ).apply {
            allowCoreThreadTimeOut(true)
        }

        @JvmStatic
        internal fun getKeepAliveSslFactory(): SSLSocketFactory {
            keepAliveSslFactory?.let { return it }
            synchronized(RemoteRelayClient::class.java) {
                keepAliveSslFactory?.let { return it }
                val created = KeepAliveSSLSocketFactory(HttpsURLConnection.getDefaultSSLSocketFactory())
                keepAliveSslFactory = created
                return created
            }
        }

        private fun buildProxyRequestJson(
            targetUuid: String,
            rpcPath: String,
            reqHeaders: Map<String, String>?,
            reqBody: ByteArray?,
            streaming: Boolean,
        ): String {
            return try {
                val obj = JSONObject()
                obj.put("targetInstanceUuid", targetUuid)
                obj.put("rpcPath", rpcPath)
                if (reqBody != null && reqBody.isNotEmpty()) {
                    obj.put("payload", RelayCodec.base64Encode(reqBody))
                }
                val hdrs = JSONObject()
                var hasContentType = false
                if (reqHeaders != null) {
                    for ((k, v) in reqHeaders) {
                        val lk = k.lowercase(Locale.US)
                        if (lk == "content-type") {
                            hasContentType = true
                        }
                        hdrs.put(lk, v)
                    }
                }
                if (!hasContentType) {
                    hdrs.put("content-type", if (streaming) "application/connect+proto" else "application/json")
                }
                hdrs.put("x-is-streaming", if (streaming) "true" else "false")
                obj.put("headers", hdrs)
                obj.toString()
            } catch (e: Exception) {
                throw IllegalStateException("Failed to build ProxyCommandRequest JSON", e)
            }
        }

        private fun jsonToHeaderMap(obj: JSONObject?): Map<String, String> {
            val out = HashMap<String, String>()
            if (obj == null) {
                return out
            }
            val keys = obj.keys()
            while (keys.hasNext()) {
                val k = keys.next()
                if (k != null) {
                    out[k.lowercase(Locale.US)] = obj.optString(k, "")
                }
            }
            return out
        }

        private fun normalizeInstanceStatus(raw: String?): String {
            if (raw == null) return "unknown"
            val u = raw.trim().uppercase(Locale.US)
            if (u.contains("CONNECTED") && !u.contains("DISCONNECTED")) return "online"
            if (u.contains("IDLE")) return "idle"
            if (u.contains("DISCONNECTED")) return "offline"
            return "unknown"
        }

        private fun parseGoogleError(httpStatus: Int, body: String?): ErrorInfo {
            var message = "HTTP $httpStatus"
            var statusStr = ""
            if (body != null && body.trim().isNotEmpty()) {
                try {
                    val root = JSONObject(body)
                    val err = root.optJSONObject("error")
                    if (err != null) {
                        val m = err.optString("message", "").trim()
                        if (m.isNotEmpty()) message = m
                        statusStr = err.optString("status", "")
                    } else {
                        val m = root.optString("message", "").trim()
                        if (m.isNotEmpty()) message = m
                        val c = root.optString("code", "").trim()
                        val cc = RelayCodec.mapConnectCodeToCanonical(c)
                        if (cc > 0) {
                            return ErrorInfo(message, cc)
                        }
                    }
                } catch (_: Exception) {
                    val snippet = body.trim()
                    message = if (snippet.length > 240) snippet.substring(0, 240) else snippet
                }
            }
            val canonical = RelayCodec.mapGoogleStatusToCanonical(statusStr, httpStatus)
            return ErrorInfo(message, canonical)
        }

        private fun parseConnectOrRawError(httpStatus: Int, decodedPayload: ByteArray?): ErrorInfo {
            val text = if (decodedPayload != null && decodedPayload.isNotEmpty()) {
                String(decodedPayload, StandardCharsets.UTF_8)
            } else {
                ""
            }
            if (text.trim().isNotEmpty()) {
                try {
                    val obj = JSONObject(text)
                    val codeStr = obj.optString("code", "")
                    val msg = obj.optString("message", "").trim()
                    val cc = RelayCodec.mapConnectCodeToCanonical(codeStr)
                    if (cc > 0) {
                        return ErrorInfo(msg.ifEmpty { codeStr }, cc)
                    }
                    if (msg.isNotEmpty()) {
                        return ErrorInfo(msg, RelayCodec.mapHttpStatusToCanonical(httpStatus))
                    }
                } catch (_: Exception) {
                }
            }
            return ErrorInfo(
                text.ifEmpty { "HTTP $httpStatus" },
                RelayCodec.mapHttpStatusToCanonical(httpStatus),
            )
        }

        @Throws(IOException::class)
        private fun readStreamUtf8(inStream: InputStream?): String {
            if (inStream == null) {
                return ""
            }
            inStream.use { input ->
                val bos = ByteArrayOutputStream()
                val buf = ByteArray(8192)
                var n: Int
                while (input.read(buf).also { n = it } != -1) {
                    bos.write(buf, 0, n)
                }
                return String(bos.toByteArray(), StandardCharsets.UTF_8)
            }
        }

        private fun safeOnError(listener: StreamListener?, status: Int, canonicalCode: Int, msg: String?) {
            if (listener == null) return
            try {
                listener.onError(status, canonicalCode, msg)
            } catch (_: Throwable) {
            }
        }
    }
}

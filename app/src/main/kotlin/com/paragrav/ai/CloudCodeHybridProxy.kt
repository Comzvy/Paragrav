package com.paragrav.ai

import android.content.Context
import android.os.Looper
import android.util.Log
import com.paragrav.core.CoreRuntimeState
import com.paragrav.core.CoreServerService
import com.paragrav.gateway.SystemGatewayServer
import com.paragrav.net.TcpKeepAlive
import com.paragrav.oauth.GoogleAccountManager
import com.paragrav.oauth.GoogleAccountPool
import com.paragrav.remote.RemoteAuthClient
import org.json.JSONArray
import org.json.JSONObject
import java.io.ByteArrayInputStream
import java.io.ByteArrayOutputStream
import java.io.EOFException
import java.io.IOException
import java.io.InputStream
import java.io.OutputStream
import java.net.HttpURLConnection
import java.net.InetAddress
import java.net.Socket
import java.net.SocketException
import java.net.URL
import java.nio.charset.StandardCharsets
import java.security.KeyStore
import java.security.MessageDigest
import java.security.SecureRandom
import java.security.cert.CertificateException
import java.security.cert.CertificateFactory
import java.security.cert.X509Certificate
import java.text.SimpleDateFormat
import java.util.ArrayList
import java.util.Collections
import java.util.HashSet
import java.util.LinkedHashSet
import java.util.Locale
import java.util.TimeZone
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.LinkedBlockingQueue
import java.util.concurrent.RejectedExecutionHandler
import java.util.concurrent.SynchronousQueue
import java.util.concurrent.ThreadFactory
import java.util.concurrent.ThreadPoolExecutor
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicInteger
import java.util.concurrent.atomic.AtomicLong
import java.util.concurrent.atomic.AtomicReference
import java.util.zip.GZIPInputStream
import javax.net.ssl.HttpsURLConnection
import javax.net.ssl.SSLContext
import javax.net.ssl.SSLException
import javax.net.ssl.SSLSocketFactory
import javax.net.ssl.TrustManager
import javax.net.ssl.TrustManagerFactory
import javax.net.ssl.X509TrustManager

/**
 * Local CloudCode reverse proxy (`http://127.0.0.1:<gwPort>/cloudcode/...`) that:
 * 1. Injects the currently active Google Account's OAuth token and `cloudaicompanionProject`
 *    so switching Google accounts takes effect immediately without restarting `language_server`.
 * 2. Coexists with Custom API Key (BYOK) models by injecting them into
 *    `/v1internal:fetchAvailableModels` and translating `generateContent`/`streamGenerateContent`
 *    requests to OpenAI / Anthropic / GenAI upstreams with full auto-failover.
 */
object CloudCodeHybridProxy {

    internal const val LOCAL_HF_PROFILE_ID = "local-huggingface"

    interface LocalModelLoader {
        fun ensureLoaded(context: Context?, modelId: String?, timeoutMs: Int): Boolean

        fun beginRequest() {}

        fun endRequest() {}

        fun getEffectiveContextTokens(modelId: String?): Int = 0
    }

    private const val TAG = "CloudCodeHybridProxy"

    internal const val CONNECT_TIMEOUT_MS = 15_000
    /** 5-minute per-read timeout for SSE streams (paired with 30s kernel TCP keepalive probes). */
    internal const val STREAM_READ_TIMEOUT_MS = 300_000
    /** 5-minute read timeout for non-streaming model inference RPCs. */
    internal const val GENERATE_READ_TIMEOUT_MS = 300_000
    /** 60-second read timeout for metadata/control RPCs (loadCodeAssist, fetchAvailableModels, countTokens). */
    internal const val NON_STREAM_READ_TIMEOUT_MS = 60_000
    /** Idle seconds before kernel sends first TCP keepalive probe (Android default is 7200s). */
    internal const val TCP_KEEPIDLE_SEC = TcpKeepAlive.TCP_KEEPIDLE_SEC
    /** Seconds between unacknowledged TCP keepalive probes. */
    internal const val TCP_KEEPINTVL_SEC = TcpKeepAlive.TCP_KEEPINTVL_SEC
    /** Unacknowledged TCP keepalive probes before failing a dead half-open peer (~60s total). */
    internal const val TCP_KEEPCNT_PROBES = TcpKeepAlive.TCP_KEEPCNT_PROBES
    /** Linux TCP_USER_TIMEOUT in milliseconds (caps unacked retransmission/probe stall at 60s). */
    internal const val TCP_USER_TIMEOUT_MS = TcpKeepAlive.TCP_USER_TIMEOUT_MS

    const val DEFAULT_CLOUDCODE_URL = "https://daily-cloudcode-pa.googleapis.com"

    private val CLOUDCODE_HOSTS = arrayOf(
        DEFAULT_CLOUDCODE_URL,
        "https://cloudcode-pa.googleapis.com"
    )
    private const val TOKEN_REFRESH_MARGIN_MS = 60_000L
    private const val PROJECT_CACHE_TTL_MS = 10 * 60_000L

    /**
     * Hard cap on decompressed (gunzipped) upstream/request body bytes, mirroring the shipped
     * `byok-proxy.mjs` `maxOutputLength` semantics. Prevents a tiny hostile gzip body
     * (e.g. ~64 KiB of zero bytes) from expanding into an unbounded heap allocation.
     */
    internal const val MAX_DECOMPRESSED_BYTES = 64 * 1024 * 1024
    internal const val COMPACT_LOCAL_CATALOG_MAX_TOKENS_FLOOR = 131072L

    private const val IO_BUF_SIZE = 8192
    private val CRLF_BYTES = "\r\n".toByteArray(StandardCharsets.US_ASCII)
    private val CHUNK_TERMINATOR_BYTES = "0\r\n\r\n".toByteArray(StandardCharsets.US_ASCII)
    private val SHARED_SECURE_RANDOM = SecureRandom()

    private val ISO_PATTERNS = arrayOf(
        "yyyy-MM-dd'T'HH:mm:ss'Z'",
        "yyyy-MM-dd'T'HH:mm:ss.SSS'Z'",
        "yyyy-MM-dd'T'HH:mm:ssXXX",
        "yyyy-MM-dd'T'HH:mm:ss.SSSXXX"
    )

    private val ISO_FORMATTERS: ThreadLocal<Array<SimpleDateFormat>> =
        object : ThreadLocal<Array<SimpleDateFormat>>() {
            override fun initialValue(): Array<SimpleDateFormat> {
                val utc = TimeZone.getTimeZone("UTC")
                return Array(ISO_PATTERNS.size) { idx ->
                    SimpleDateFormat(ISO_PATTERNS[idx], Locale.US).apply {
                        isLenient = false
                        timeZone = utc
                    }
                }
            }
        }

    private val CANCEL_WATCH_SEQ = AtomicInteger(1)
    private val CANCEL_WATCH_EXECUTOR = ThreadPoolExecutor(
        0,
        32,
        60L,
        TimeUnit.SECONDS,
        SynchronousQueue(),
        ThreadFactory { r ->
            Thread(r, "AgyProxyCancelWatch-${CANCEL_WATCH_SEQ.getAndIncrement()}").apply {
                isDaemon = true
            }
        }
    ).apply {
        rejectedExecutionHandler = RejectedExecutionHandler { r, _ ->
            Thread(r, "AgyProxyCancelWatch-overflow-${CANCEL_WATCH_SEQ.getAndIncrement()}").apply {
                isDaemon = true
                start()
            }
        }
    }

    private val BG_SEQ = AtomicInteger(1)
    private val BG_EXECUTOR = ThreadPoolExecutor(
        4,
        4,
        30L,
        TimeUnit.SECONDS,
        LinkedBlockingQueue(),
        ThreadFactory { r ->
            Thread(r, "AgyProxyBg-${BG_SEQ.getAndIncrement()}").apply {
                isDaemon = true
            }
        }
    ).apply {
        allowCoreThreadTimeOut(true)
    }

    private val ACCOUNT_CACHE = ConcurrentHashMap<String, CachedAccountAuth>()
    private val AUTH_REFRESH_LOCK = Any()
    private val CLOUD_CODE_URL_LOCK = Any()
    private val PROXY_EPOCH = AtomicInteger(0)

    @Volatile private var localModelLoader: LocalModelLoader? = null
    @Volatile private var switchedAccountOverrideId: String? = null
    @Volatile private var coreRoutedThroughProxy: Boolean = false
    @Volatile private var coreLaunchedWithProxy: Boolean = false
    @Volatile private var loopbackSslFactory: SSLSocketFactory? = null
    @Volatile private var keepAliveSslFactory: SSLSocketFactory? = null
    @Volatile private var lastCatalogInvalidationMs: Long = 0L

    /**
     * Orchestrator routing state is kept per request mode. Local sessions (core routed through the
     * Android proxy) and strict-OAuth-passthrough sessions (Remote Desktop LAN bridge) each have
     * their own slot, so a catalog fetched on one path can never corrupt the other's routing.
     */
    private val LOCAL_ORCHESTRATOR_STATE = OrchestratorRoutingState()
    private val STRICT_ORCHESTRATOR_STATE = OrchestratorRoutingState()

    /** Per-mode orchestrator catalog facts (see [orchestratorStateFor]). */
    internal class OrchestratorRoutingState {
        @Volatile @JvmField var hasNativeEnabledOrchestrator: Boolean = false
        @Volatile @JvmField var syntheticOrchestratorFallbackModel: String? = null
    }

    internal class ContextOverflowInfo(
        @JvmField val nCtx: Int,
        @JvmField val nPromptTokens: Int
    )

    private class CachedAccountAuth {
        @Volatile var accessToken: String = ""
        @Volatile var expiryMs: Long = 0L
        @Volatile var projectId: String = ""
        @Volatile var projectFetchedAtMs: Long = 0L
    }

    /** Outcome of a runtime `SetCloudCodeURL` routing transition / cache invalidation. */
    enum class TransitionResult {
        /** Running core is confirmed on the desired Direct/Proxy endpoint (or already unpinned direct). */
        APPLIED,
        /** Core is currently stopped/restarting or changed `readyGeneration`; no restart fallback needed. */
        SKIPPED_CORE_RESTARTING,
        /** Core stayed on the same generation, but the `SetCloudCodeURL` RPC failed. */
        RPC_FAILED
    }

    internal enum class AttemptOutcome {
        SUCCEEDED, FAILOVER_RETRYABLE, TERMINAL_ERROR, COMMITTED_ERROR
    }

    internal class ByokAttemptResult(
        @JvmField val outcome: AttemptOutcome,
        @JvmField val decision: AiProfileHealth.FailureDecision?,
        @JvmField val httpStatus: Int,
        @JvmField val contentType: String,
        @JvmField val errorBody: String,
        @JvmField val retryAfter: String? = null
    )

    private class PendingByokEntry(
        val modelKey: String,
        val disp: String,
        val supportsThinking: Boolean,
        val supportsImages: Boolean,
        val maxTokens: Long,
        val maxOutputTokens: Long,
        val tagTitle: String,
        val disabled: Boolean
    )

    internal class AccessTokenResolution(
        @JvmField val token: String,
        @JvmField val httpStatus: Int,
        @JvmField val errorMessage: String
    )

    private class UpstreamConnectionResult(
        val conn: HttpURLConnection?,
        val status: Int,
        val activeAccount: GoogleAccountPool.AccountEntry?,
        val errorMessage: String
    )

    private class OpenedGoogleConn(
        val conn: HttpURLConnection,
        val status: Int
    )

    private class UpstreamResponse(
        val status: Int,
        val contentType: String,
        val contentEncoding: String?,
        val bodyBytes: ByteArray
    )

    internal class DecompressedPayloadTooLargeException(message: String) : IOException(message)

    /** Functional hook for resolving latest routing target inside [CLOUD_CODE_URL_LOCK] (unit-testable). */
    internal interface RuntimeTransitionStateProvider {
        fun shouldUseLocalProxy(): Boolean
        fun resolveGatewayPort(): Int
        fun resolveGatewayToken(): String? = null
    }

    /** Functional hook for posting a `SetCloudCodeURL` request (unit-testable). */
    internal fun interface CloudCodeUrlPoster {
        fun post(port: Int, csrf: String, cloudCodeUrl: String, wantProxy: Boolean): Boolean
    }

    /** Functional hook for setting integer socket options (unit-testable outside Android). */
    internal fun interface IntSockOptSetter : TcpKeepAlive.IntSockOptSetter

    internal fun interface UpstreamAttemptOpener<T> {
        @Throws(IOException::class)
        fun open(forceFreshConnection: Boolean): T
    }

    /**
     * OutputStream wrapper tracking whether response status/headers have started hitting
     * the client socket, preventing illegal mid-stream 502 injection or post-header failover.
     */
    internal class CommitTrackingOutputStream(private val delegate: OutputStream) : OutputStream() {
        private val committed = AtomicBoolean(false)

        fun isCommitted(): Boolean = committed.get()

        @Throws(IOException::class)
        override fun write(b: Int) {
            committed.set(true)
            delegate.write(b)
        }

        @Throws(IOException::class)
        override fun write(b: ByteArray) {
            if (b.isNotEmpty()) {
                committed.set(true)
            }
            delegate.write(b)
        }

        @Throws(IOException::class)
        override fun write(b: ByteArray, off: Int, len: Int) {
            if (len > 0) {
                committed.set(true)
            }
            delegate.write(b, off, len)
        }

        @Throws(IOException::class)
        override fun flush() {
            delegate.flush()
        }

        @Throws(IOException::class)
        override fun close() {
            delegate.close()
        }
    }

    /**
     * Tracks chunk count, transferred bytes, total duration, and time since last upstream chunk
     * so mid-stream aborts and timeouts log actionable diagnostics.
     */
    internal class StreamMetrics {
        private val startNanos: Long
        @Volatile private var lastActivityNanos: Long
        private val chunks = AtomicInteger(0)
        private val bytes = AtomicLong(0L)

        init {
            val now = System.nanoTime()
            startNanos = now
            lastActivityNanos = now
        }

        fun markActivity() {
            lastActivityNanos = System.nanoTime()
        }

        fun recordChunk(byteCount: Int) {
            if (byteCount > 0) {
                chunks.incrementAndGet()
                bytes.addAndGet(byteCount.toLong())
                lastActivityNanos = System.nanoTime()
            }
        }

        fun getChunks(): Int = chunks.get()

        fun getBytes(): Long = bytes.get()

        fun getElapsedMs(): Long = maxOf(0L, (System.nanoTime() - startNanos) / 1_000_000L)

        fun getIdleMs(): Long = maxOf(0L, (System.nanoTime() - lastActivityNanos) / 1_000_000L)

        fun formatSummary(subPath: String?): String =
            "subPath=${subPath ?: ""} chunks=${chunks.get()} bytes=${bytes.get()}" +
                " elapsedMs=${getElapsedMs()} idleMs=${getIdleMs()}"
    }

    /**
     * Delegating SSLSocketFactory that enables TCP `SO_KEEPALIVE` and tunes kernel
     * `TCP_KEEPIDLE=30s`, `TCP_KEEPINTVL=10s`, `TCP_KEEPCNT=3`, and
     * `TCP_USER_TIMEOUT=60s` on every upstream socket so NAT middleboxes keep long
     * idle SSE streams alive and dead half-open peers fail within ~60s instead of 2 hours.
     */
    internal class KeepAliveSSLSocketFactory(
        private val delegate: SSLSocketFactory
    ) : SSLSocketFactory() {

        companion object {
            private val LOGGED_TUNE_OUTCOME = AtomicBoolean(false)

            private fun configure(s: Socket?): Boolean {
                if (s == null) return false
                val mode = TcpKeepAlive.configureWithMode(s)
                if (TcpKeepAlive.MODE_ANDROID_OS == mode) {
                    if (LOGGED_TUNE_OUTCOME.compareAndSet(false, true)) {
                        logInfo(
                            "Upstream TCP keepalive tuned via Os.setsockoptInt (idle=$TCP_KEEPIDLE_SEC" +
                                "s, intvl=$TCP_KEEPINTVL_SEC" +
                                "s, cnt=$TCP_KEEPCNT_PROBES, userTimeout=$TCP_USER_TIMEOUT_MS" + "ms)"
                        )
                    }
                    return true
                }
                if (TcpKeepAlive.MODE_JDK_EXTENDED == mode) {
                    if (LOGGED_TUNE_OUTCOME.compareAndSet(false, true)) {
                        logInfo(
                            "Upstream TCP keepalive tuned via ExtendedSocketOptions (idle=$TCP_KEEPIDLE_SEC" +
                                "s, intvl=$TCP_KEEPINTVL_SEC" +
                                "s, cnt=$TCP_KEEPCNT_PROBES)"
                        )
                    }
                    return true
                }
                if (TcpKeepAlive.getAndroidSdkInt() > 0 && s.isConnected &&
                    LOGGED_TUNE_OUTCOME.compareAndSet(false, true)
                ) {
                    logWarn("Upstream TCP keepalive kernel tuning unavailable; using SO_KEEPALIVE default only")
                }
                return false
            }

            private fun configureAndReturn(s: Socket): Socket {
                configure(s)
                return s
            }
        }

        override fun getDefaultCipherSuites(): Array<String> = delegate.defaultCipherSuites

        override fun getSupportedCipherSuites(): Array<String> = delegate.supportedCipherSuites

        @Throws(IOException::class)
        override fun createSocket(): Socket = configureAndReturn(delegate.createSocket())

        @Throws(IOException::class)
        override fun createSocket(s: Socket, host: String, port: Int, autoClose: Boolean): Socket {
            val tuned = configure(s)
            val ssl = delegate.createSocket(s, host, port, autoClose)
            if (!tuned) {
                configure(ssl)
            } else {
                try {
                    ssl.keepAlive = true
                } catch (_: Exception) {
                }
            }
            return ssl
        }

        @Throws(IOException::class)
        override fun createSocket(host: String, port: Int): Socket =
            configureAndReturn(delegate.createSocket(host, port))

        @Throws(IOException::class)
        override fun createSocket(host: String, port: Int, localHost: InetAddress, localPort: Int): Socket =
            configureAndReturn(delegate.createSocket(host, port, localHost, localPort))

        @Throws(IOException::class)
        override fun createSocket(host: InetAddress, port: Int): Socket =
            configureAndReturn(delegate.createSocket(host, port))

        @Throws(IOException::class)
        override fun createSocket(
            address: InetAddress,
            port: Int,
            localAddress: InetAddress,
            localPort: Int
        ): Socket = configureAndReturn(delegate.createSocket(address, port, localAddress, localPort))
    }

    /**
     * Watches the local client socket input stream for peer EOF/reset (e.g. when
     * `language_server` cancels an active stream) and invokes `onDisconnect`
     * to immediately abort the blocked upstream connection.
     */
    internal class ClientDisconnectWatcher(
        clientIn: InputStream,
        onDisconnect: Runnable?
    ) {
        private val active = AtomicBoolean(true)
        private val disconnected = AtomicBoolean(false)
        private val workerThread = AtomicReference<Thread?>(null)

        init {
            CANCEL_WATCH_EXECUTOR.execute {
                val cur = Thread.currentThread()
                workerThread.set(cur)
                try {
                    if (!active.get()) {
                        return@execute
                    }
                    try {
                        while (active.get()) {
                            val b = clientIn.read()
                            if (b == -1) {
                                break
                            }
                        }
                    } catch (_: IOException) {
                    }
                    if (active.compareAndSet(true, false)) {
                        disconnected.set(true)
                        if (onDisconnect != null) {
                            try {
                                onDisconnect.run()
                            } catch (_: Throwable) {
                            }
                        }
                    }
                } finally {
                    workerThread.compareAndSet(cur, null)
                    // Clear any interrupt delivered by stop() before returning pooled thread.
                    Thread.interrupted()
                }
            }
        }

        fun wasDisconnected(): Boolean = disconnected.get()

        fun stop() {
            active.set(false)
            workerThread.get()?.interrupt()
        }
    }

    // -------------------------------------------------------------------------
    // Local Model & Context Overflow Helpers
    // -------------------------------------------------------------------------

    @JvmStatic
    internal fun isManagedLocalProfile(spec: AiProfileStore.ProfileSpec?): Boolean {
        if (spec == null) return false
        if (LOCAL_HF_PROFILE_ID == spec.id) return true
        return spec.rawJson != null && spec.rawJson.optBoolean("managedLocalLlm", false)
    }

    @JvmStatic
    internal fun isManagedLocalProfileJson(profileJson: JSONObject?): Boolean {
        if (profileJson == null) return false
        if (LOCAL_HF_PROFILE_ID == profileJson.optString("id", "")) return true
        return profileJson.optBoolean("managedLocalLlm", false)
    }

    @JvmStatic
    internal fun isLocalProfile(spec: AiProfileStore.ProfileSpec?): Boolean {
        if (spec == null) return false
        return isManagedLocalProfile(spec) || AiModelManager.isLoopbackBaseUrl(spec.baseUrl)
    }

    @JvmStatic
    internal fun shouldCompactLocalPrompt(spec: AiProfileStore.ProfileSpec?): Boolean {
        if (spec == null) return false
        if (spec.rawJson != null && spec.rawJson.has("compactLocalPrompt")) {
            return spec.rawJson.optBoolean("compactLocalPrompt", false)
        }
        return LOCAL_HF_PROFILE_ID == spec.id
    }

    @JvmStatic
    internal fun resolveMaxLocalTools(spec: AiProfileStore.ProfileSpec?): Int {
        val configured = spec?.rawJson?.optInt("maxLocalTools", 0) ?: 0
        return if (configured > 0) maxOf(4, configured) else 24
    }

    @JvmStatic
    internal fun parseContextOverflowError(httpStatus: Int, errBody: String?): ContextOverflowInfo? {
        if (httpStatus != 400 || errBody.isNullOrEmpty()) {
            return null
        }
        val lower = errBody.lowercase(Locale.US)
        if (!lower.contains("exceed_context_size_error") &&
            !lower.contains("exceeds the available context size")
        ) {
            return null
        }
        var nCtx = 0
        var nPrompt = 0
        try {
            val obj = JSONObject(errBody)
            val err = obj.optJSONObject("error")
            val src = err ?: obj
            nCtx = src.optInt("n_ctx", obj.optInt("n_ctx", 0))
            nPrompt = src.optInt("n_prompt_tokens", obj.optInt("n_prompt_tokens", 0))
        } catch (_: Exception) {
        }
        if (nCtx <= 0) {
            nCtx = parseIntAfterMarker(lower, "available context size (")
        }
        if (nPrompt <= 0) {
            nPrompt = parseIntAfterMarker(lower, "request (")
        }
        return ContextOverflowInfo(nCtx, nPrompt)
    }

    private fun parseIntAfterMarker(text: String, marker: String): Int {
        val idx = text.indexOf(marker)
        if (idx < 0) return 0
        val start = idx + marker.length
        var end = start
        while (end < text.length && text[end].isDigit()) {
            end++
        }
        if (end <= start) return 0
        return try {
            text.substring(start, end).toInt()
        } catch (_: NumberFormatException) {
            0
        }
    }

    @JvmStatic
    internal fun computeTighterRetryContextBudget(info: ContextOverflowInfo?, previousCtx: Int): Int {
        val baseCtx = if (info != null && info.nCtx > 0) {
            info.nCtx
        } else if (previousCtx > 0) {
            previousCtx
        } else {
            4096
        }
        var tightened = (baseCtx * 0.72).toInt()
        if (previousCtx > 0 && tightened >= previousCtx) {
            tightened = previousCtx / 2
        }
        if (info != null && info.nCtx > 0 && info.nPromptTokens > info.nCtx) {
            val ratioTarget = ((info.nCtx.toLong() * info.nCtx.toLong() * 75L) /
                (100L * info.nPromptTokens.toLong())).toInt()
            if (ratioTarget > 0 && ratioTarget < tightened) {
                tightened = ratioTarget
            }
        }
        val upperCap = maxOf(1024, baseCtx - 256)
        return maxOf(1024, minOf(tightened, upperCap))
    }

    @JvmStatic
    fun setLocalModelLoader(loader: LocalModelLoader?) {
        localModelLoader = loader
    }

    @JvmStatic
    internal fun getLocalModelLoader(): LocalModelLoader? = localModelLoader

    // -------------------------------------------------------------------------
    // Orchestrator & Catalog Quota State
    // -------------------------------------------------------------------------

    private fun orchestratorStateFor(strictOAuthPassthrough: Boolean): OrchestratorRoutingState =
        if (strictOAuthPassthrough) STRICT_ORCHESTRATOR_STATE else LOCAL_ORCHESTRATOR_STATE

    private fun isOrchestratorModelKey(k: String?): Boolean =
        "gemini-pro-coordinator" == k ||
            "gemini-pro-orchestrator" == k ||
            (k != null && k.startsWith("gemini-pro-orchestrator-"))

    /**
     * Returns true when a catalog model entry reports an exhausted quota with no past reset.
     * Mirrors isCatalogQuotaExhausted() in the JS BYOK proxies so all implementations
     * agree on when a native Google Orchestrator/model should stop counting as usable.
     */
    @JvmStatic
    internal fun isCatalogQuotaExhausted(entry: JSONObject?, nowMs: Long): Boolean {
        if (entry == null) return false
        val quota = entry.optJSONObject("quotaInfo") ?: return false
        val rem = quota.optDouble("remainingFraction", Double.NaN)
        if (rem.isNaN() || rem > 0.0) return false
        val resetMs = parseCatalogResetTimeMs(quota.opt("resetTime"))
        return !(resetMs > 0L && resetMs <= nowMs)
    }

    private fun parseCatalogResetTimeMs(rt: Any?): Long {
        if (rt == null) return 0L
        if (rt is JSONObject) {
            val sec = rt.optDouble("seconds", 0.0)
            val nanos = rt.optDouble("nanos", 0.0)
            if (sec.isFinite() && sec > 0.0) {
                return (sec * 1000.0).toLong() + (nanos / 1e6).toLong()
            }
            return 0L
        }
        if (rt is Number) {
            val d = rt.toDouble()
            if (!d.isFinite() || d <= 0.0) return 0L
            return if (d > 1e12) d.toLong() else (d * 1000.0).toLong()
        }
        if (rt is String) {
            val s = rt.trim()
            if (s.isEmpty()) return 0L
            try {
                val d = s.toDouble()
                if (d.isFinite() && d > 0.0) {
                    return if (d > 1e12) d.toLong() else (d * 1000.0).toLong()
                }
            } catch (_: NumberFormatException) {
            }
            val fmts = ISO_FORMATTERS.get() ?: return 0L
            for (fmt in fmts) {
                try {
                    val dt = fmt.parse(s)
                    if (dt != null) return dt.time
                } catch (_: Exception) {
                }
            }
        }
        return 0L
    }

    // -------------------------------------------------------------------------
    // Routing Transitions & Seamless Account Switching
    // -------------------------------------------------------------------------

    /** Clears any seamless-switch account override (called when core launches or restarts). */
    @JvmStatic
    fun clearSwitchedAccountOverride() {
        synchronized(CLOUD_CODE_URL_LOCK) {
            switchedAccountOverrideId = null
            coreRoutedThroughProxy = false
            coreLaunchedWithProxy = false
        }
        ACCOUNT_CACHE.clear()
    }

    /** True while a seamless Google account-switch override is active for the current core lifetime. */
    @JvmStatic
    fun hasSwitchedAccountOverride(): Boolean {
        val id = switchedAccountOverrideId
        return !id.isNullOrEmpty()
    }

    /** Records whether the running `language_server` is currently pointed at the local proxy. */
    @JvmStatic
    fun setCoreRoutedThroughProxy(routedThroughProxy: Boolean) {
        synchronized(CLOUD_CODE_URL_LOCK) {
            coreRoutedThroughProxy = routedThroughProxy
        }
    }

    /** True when the running `language_server` is currently routed through `/cloudcode`. */
    @JvmStatic
    fun isCoreRoutedThroughProxy(): Boolean {
        synchronized(CLOUD_CODE_URL_LOCK) {
            return coreRoutedThroughProxy
        }
    }

    /** Records whether the running `language_server` was launched with `--cloud_code_endpoint` / `CLOUD_CODE_URL`. */
    @JvmStatic
    fun setCoreLaunchedWithProxy(launchedWithProxy: Boolean) {
        synchronized(CLOUD_CODE_URL_LOCK) {
            coreLaunchedWithProxy = launchedWithProxy
        }
    }

    /** True when the running `language_server` process was launched pointing at `/cloudcode`. */
    @JvmStatic
    fun isCoreLaunchedWithProxy(): Boolean {
        synchronized(CLOUD_CODE_URL_LOCK) {
            return coreLaunchedWithProxy
        }
    }

    /**
     * Atomically evaluates whether a newly launching `language_server` should route
     * CloudCode traffic through the local proxy and records both [coreRoutedThroughProxy]
     * and [coreLaunchedWithProxy] under [CLOUD_CODE_URL_LOCK], ensuring CLI args and env
     * vars share one decision.
     */
    @JvmStatic
    fun resolveAndRecordLaunchProxyMode(context: Context?): Boolean {
        synchronized(CLOUD_CODE_URL_LOCK) {
            val useLocalProxy = AiModelManager.shouldUseLocalCloudCodeProxy(
                context,
                hasSwitchedAccountOverride()
            )
            coreRoutedThroughProxy = useLocalProxy
            coreLaunchedWithProxy = useLocalProxy
            return useLocalProxy
        }
    }

    /**
     * Resolves the effective `Authorization` header for an upstream Google request.
     * When `strictOAuthPassthrough == true` (e.g. Remote Desktop LAN bridge), Desktop's
     * incoming `Authorization` header is ALWAYS preserved verbatim and Android's
     * `overrideAccessToken` is never applied.
     */
    @JvmOverloads
    @JvmStatic
    fun resolveEffectiveAuthorizationHeader(
        incomingAuthHeader: String?,
        overrideAccessToken: String?,
        strictOAuthPassthrough: Boolean = false
    ): String {
        if (!strictOAuthPassthrough && overrideAccessToken != null && overrideAccessToken.trim().isNotEmpty()) {
            return "Bearer ${overrideAccessToken.trim()}"
        }
        return incomingAuthHeader?.trim() ?: ""
    }

    @JvmStatic
    internal fun shouldApplySwitchedAccountOverride(
        strictOAuthPassthrough: Boolean,
        overrideId: String?
    ): Boolean = !strictOAuthPassthrough && !overrideId.isNullOrEmpty()

    @JvmStatic
    internal fun shouldCacheLoadCodeAssistProject(
        strictOAuthPassthrough: Boolean,
        isLoadCodeAssist: Boolean,
        hasActiveAccount: Boolean
    ): Boolean = !strictOAuthPassthrough && isLoadCodeAssist && hasActiveAccount

    @JvmStatic
    internal fun setSwitchedAccountOverrideIfCoreRunning(accountId: String?): Boolean {
        synchronized(CLOUD_CODE_URL_LOCK) {
            if (CoreRuntimeState.serverUrl == null || CoreRuntimeState.restarting) {
                return false
            }
            switchedAccountOverrideId = accountId
            return true
        }
    }

    /**
     * Called when the active Google account is switched seamlessly.
     * Pre-warms the new account's access token & project ID, then tells `language_server`
     * to route through `/cloudcode` and clear its in-memory caches via `SetCloudCodeURL`.
     */
    @JvmStatic
    fun onActiveAccountSwitched(
        context: Context?,
        target: GoogleAccountPool.AccountEntry?
    ): TransitionResult {
        if (context == null || target == null) {
            return TransitionResult.SKIPPED_CORE_RESTARTING
        }
        val app = context.applicationContext ?: context

        val onMain = try {
            Looper.myLooper() == Looper.getMainLooper()
        } catch (_: Throwable) {
            false
        }
        if (onMain) {
            if (CoreRuntimeState.serverUrl == null || CoreRuntimeState.restarting) {
                return TransitionResult.SKIPPED_CORE_RESTARTING
            }
            BG_EXECUTOR.execute {
                if (!setSwitchedAccountOverrideIfCoreRunning(target.id)) {
                    return@execute
                }
                prewarmSwitchedAccount(app, target)
                val res = invalidateCoreCaches(app)
                if (shouldRestartCoreAfterFailedTransition(app, res)) {
                    logWarn("Direct->Proxy switch failed during account switch; restarting core")
                    CoreServerService.restartCore(app)
                } else if (res == TransitionResult.RPC_FAILED) {
                    logWarn("Proxy->Proxy SetCloudCodeURL cache invalidation RPC failed during account switch")
                }
            }
            return TransitionResult.APPLIED
        }
        if (!setSwitchedAccountOverrideIfCoreRunning(target.id)) {
            return TransitionResult.SKIPPED_CORE_RESTARTING
        }
        prewarmSwitchedAccount(app, target)
        return invalidateCoreCaches(app)
    }

    private fun prewarmSwitchedAccount(app: Context, target: GoogleAccountPool.AccountEntry) {
        try {
            val res = resolveAccessToken(app, target, false)
            if (res.token.isNotEmpty()) {
                resolveProjectId(app, target.id, res.token)
            }
        } catch (e: Exception) {
            logWarn("Pre-warm on account switch warning: ${e.message}")
        }
    }

    /**
     * Returns `true` only when a `SetCloudCodeURL` RPC genuinely failed on a running
     * core ([TransitionResult.RPC_FAILED]) and left it on the wrong Direct/Proxy routing mode.
     * Never returns `true` for [TransitionResult.SKIPPED_CORE_RESTARTING].
     */
    @JvmStatic
    fun shouldRestartCoreAfterFailedTransition(
        result: TransitionResult?,
        wantProxy: Boolean,
        currentlyProxied: Boolean
    ): Boolean = result == TransitionResult.RPC_FAILED && (wantProxy != currentlyProxied)

    /**
     * Re-reads the latest desired and current Direct/Proxy routing state under
     * [CLOUD_CODE_URL_LOCK] to decide whether a [TransitionResult.RPC_FAILED]
     * transition requires restarting the core.
     */
    @JvmStatic
    fun shouldRestartCoreAfterFailedTransition(
        context: Context?,
        result: TransitionResult?
    ): Boolean {
        if (context == null || result != TransitionResult.RPC_FAILED) {
            return false
        }
        val app = context.applicationContext ?: context
        synchronized(CLOUD_CODE_URL_LOCK) {
            if (CoreRuntimeState.serverUrl == null || CoreRuntimeState.restarting) {
                return false
            }
            val wantProxy = AiModelManager.shouldUseLocalCloudCodeProxy(
                app,
                hasSwitchedAccountOverride()
            )
            return shouldRestartCoreAfterFailedTransition(result, wantProxy, coreRoutedThroughProxy)
        }
    }

    /** Backward-compatible boolean overload for [shouldRestartCoreAfterFailedTransition]. */
    @JvmStatic
    fun shouldRestartCoreAfterFailedTransition(
        transitionSucceeded: Boolean,
        wantProxy: Boolean,
        currentlyProxied: Boolean
    ): Boolean = shouldRestartCoreAfterFailedTransition(
        if (transitionSucceeded) TransitionResult.APPLIED else TransitionResult.RPC_FAILED,
        wantProxy,
        currentlyProxied
    )

    /**
     * Returns `true` when the desired state requires the local `/cloudcode` proxy (`wantProxy`)
     * but the running `language_server` process was launched without `--cloud_code_endpoint` /
     * `CLOUD_CODE_URL` (`!launchedWithProxy`).
     *
     * Because `language_server` periodically resets runtime `SetCloudCodeURL` overrides back to
     * its startup default (`https://daily-cloudcode-pa.googleapis.com` when unpinned), a
     * Direct->Proxy transition must restart the core so the proxy endpoint is pinned at launch.
     */
    @JvmStatic
    fun shouldRestartCoreForDirectToProxy(
        wantProxy: Boolean,
        launchedWithProxy: Boolean
    ): Boolean = wantProxy && !launchedWithProxy

    /**
     * Re-reads the latest desired proxy mode and launch-time proxy pinning under
     * [CLOUD_CODE_URL_LOCK] to decide whether a running core must restart to switch from
     * unpinned Direct mode to the local `/cloudcode` proxy.
     */
    @JvmStatic
    fun shouldRestartCoreForDirectToProxy(context: Context?): Boolean {
        if (context == null) return false
        val app = context.applicationContext ?: context
        synchronized(CLOUD_CODE_URL_LOCK) {
            if (CoreRuntimeState.serverUrl == null || CoreRuntimeState.restarting) {
                return false
            }
            val wantProxy = AiModelManager.shouldUseLocalCloudCodeProxy(
                app,
                hasSwitchedAccountOverride()
            )
            return shouldRestartCoreForDirectToProxy(wantProxy, coreLaunchedWithProxy)
        }
    }

    /**
     * Atomically evaluates a Hybrid routing update under [CLOUD_CODE_URL_LOCK] and returns
     * `true` when the caller must restart the core:
     * - Immediately (without calling `SetCloudCodeURL`) when the core was launched without
     *   `--cloud_code_endpoint` / `CLOUD_CODE_URL` and now needs the local `/cloudcode` proxy.
     * - After a live `SetCloudCodeURL` RPC fails ([TransitionResult.RPC_FAILED]) and leaves
     *   the core on the wrong Direct/Proxy routing mode.
     *
     * Proxy->Proxy saves and Proxy->Direct switches on a proxy-launched core continue to use
     * live in-place `SetCloudCodeURL` updates without restarting.
     */
    @JvmStatic
    internal fun applyHybridTransitionOrNeedsRestart(
        stateProvider: RuntimeTransitionStateProvider?,
        poster: CloudCodeUrlPoster?
    ): Boolean {
        if (stateProvider == null || poster == null) {
            return false
        }
        synchronized(CLOUD_CODE_URL_LOCK) {
            if (CoreRuntimeState.serverUrl == null || CoreRuntimeState.restarting) {
                return false
            }
            val wantProxy = stateProvider.shouldUseLocalProxy()
            if (shouldRestartCoreForDirectToProxy(wantProxy, coreLaunchedWithProxy)) {
                return true
            }
            val res = applyRuntimeCloudCodeTransition(stateProvider, poster)
            if (res != TransitionResult.RPC_FAILED) {
                return false
            }
            if (CoreRuntimeState.serverUrl == null || CoreRuntimeState.restarting) {
                return false
            }
            return shouldRestartCoreAfterFailedTransition(
                res,
                stateProvider.shouldUseLocalProxy(),
                coreRoutedThroughProxy
            )
        }
    }

    /** Public [Context] overload for [applyHybridTransitionOrNeedsRestart]. */
    @JvmStatic
    fun applyHybridTransitionOrNeedsRestart(context: Context?): Boolean {
        if (context == null) return false
        val app = context.applicationContext ?: context
        val needsRestart = applyHybridTransitionOrNeedsRestart(
            object : RuntimeTransitionStateProvider {
                override fun shouldUseLocalProxy(): Boolean =
                    AiModelManager.shouldUseLocalCloudCodeProxy(app, hasSwitchedAccountOverride())

                override fun resolveGatewayPort(): Int = AiModelManager.resolveGatewayPort(app)

                override fun resolveGatewayToken(): String? =
                    AiModelManager.readPublishedGatewayToken(app.filesDir)
            },
            CloudCodeUrlPoster { port, csrf, cloudCodeUrl, wantProxy ->
                postSetCloudCodeUrl(app, port, csrf, cloudCodeUrl, wantProxy)
            }
        )
        if (needsRestart) {
            logWarn("Hybrid Direct->Proxy or failed CloudCode transition requires core restart")
        }
        return needsRestart
    }

    @JvmOverloads
    @JvmStatic
    internal fun resolveRuntimeCloudCodeUrl(
        wantProxy: Boolean,
        currentlyProxied: Boolean,
        gwPort: Int,
        nextEpoch: Int,
        gatewayToken: String? = null
    ): String? {
        if (wantProxy) {
            return SystemGatewayServer.buildCloudCodeEndpointUrl(gwPort, gatewayToken, nextEpoch)
        }
        return if (currentlyProxied) CLOUDCODE_HOSTS[0] else null
    }

    /**
     * Serializes runtime `SetCloudCodeURL` transitions under [CLOUD_CODE_URL_LOCK].
     * Reads `serverUrl`, `httpsPort`, `csrfToken`, `readyGeneration`,
     * desired proxy mode, and gateway port INSIDE the lock so concurrent toggles always apply the
     * latest state instead of a stale pre-lock snapshot, and verifies `readyGeneration`
     * both before and after the RPC so a core restart never gets clobbered.
     */
    @JvmStatic
    internal fun applyRuntimeCloudCodeTransition(
        stateProvider: RuntimeTransitionStateProvider?,
        poster: CloudCodeUrlPoster?
    ): TransitionResult {
        if (stateProvider == null || poster == null) {
            return TransitionResult.RPC_FAILED
        }
        synchronized(CLOUD_CODE_URL_LOCK) {
            val serverUrlBefore = CoreRuntimeState.serverUrl
            val port = CoreRuntimeState.httpsPort
            val csrf = CoreRuntimeState.csrfToken
            val genBefore = CoreRuntimeState.readyGeneration
            if (serverUrlBefore == null || CoreRuntimeState.restarting ||
                port <= 0 || csrf.isNullOrEmpty()
            ) {
                return TransitionResult.SKIPPED_CORE_RESTARTING
            }
            val wantProxy = stateProvider.shouldUseLocalProxy()
            val currentlyProxied = coreRoutedThroughProxy
            if (!wantProxy && !currentlyProxied) {
                return TransitionResult.APPLIED
            }
            val gwPort = stateProvider.resolveGatewayPort()
            val gwToken = stateProvider.resolveGatewayToken()
            val nextEpoch = if (wantProxy) PROXY_EPOCH.incrementAndGet() else 0
            val cloudCodeUrl = resolveRuntimeCloudCodeUrl(wantProxy, currentlyProxied, gwPort, nextEpoch, gwToken)
                ?: return TransitionResult.APPLIED
            val ok = poster.post(port, csrf, cloudCodeUrl, wantProxy)
            if (CoreRuntimeState.serverUrl == null ||
                CoreRuntimeState.restarting ||
                CoreRuntimeState.readyGeneration != genBefore
            ) {
                return TransitionResult.SKIPPED_CORE_RESTARTING
            }
            if (!ok) {
                return TransitionResult.RPC_FAILED
            }
            coreRoutedThroughProxy = wantProxy
            return TransitionResult.APPLIED
        }
    }

    /**
     * Calls `SetCloudCodeURL` on the local `language_server` so it invokes
     * `CodeAssistClient.ClearCaches()` and immediately switches between direct Google
     * HTTP/2 and local `/cloudcode` proxy routing without restarting the core.
     */
    @JvmStatic
    fun invalidateCoreCaches(context: Context?): TransitionResult {
        if (context == null) {
            return TransitionResult.SKIPPED_CORE_RESTARTING
        }
        val app = context.applicationContext ?: context
        return applyRuntimeCloudCodeTransition(
            object : RuntimeTransitionStateProvider {
                override fun shouldUseLocalProxy(): Boolean =
                    AiModelManager.shouldUseLocalCloudCodeProxy(app, hasSwitchedAccountOverride())

                override fun resolveGatewayPort(): Int = AiModelManager.resolveGatewayPort(app)

                override fun resolveGatewayToken(): String? =
                    AiModelManager.readPublishedGatewayToken(app.filesDir)
            },
            CloudCodeUrlPoster { port, csrf, cloudCodeUrl, wantProxy ->
                postSetCloudCodeUrl(app, port, csrf, cloudCodeUrl, wantProxy)
            }
        )
    }

    private fun postSetCloudCodeUrl(
        context: Context,
        port: Int,
        csrf: String,
        cloudCodeUrl: String,
        wantProxy: Boolean
    ): Boolean {
        return postSetCloudCodeUrlHttp(port, csrf, cloudCodeUrl, wantProxy)
    }

    @JvmStatic
    internal fun postSetCloudCodeUrlHttp(
        port: Int,
        csrf: String?,
        cloudCodeUrl: String,
        wantProxy: Boolean
    ): Boolean {
        var conn: HttpURLConnection? = null
        return try {
            val url = URL(
                "http://127.0.0.1:$port/exa.language_server_pb.LanguageServerService/SetCloudCodeURL"
            )
            conn = (url.openConnection() as HttpURLConnection).apply {
                requestMethod = "POST"
                connectTimeout = 3000
                readTimeout = 5000
                doOutput = true
                setRequestProperty("Content-Type", "application/json")
                setRequestProperty("Connect-Protocol-Version", "1")
                setRequestProperty("X-Codeium-Csrf-Token", csrf ?: "")
            }

            val body = JSONObject().put("url", cloudCodeUrl)
            val bytes = body.toString().toByteArray(StandardCharsets.UTF_8)
            conn.setFixedLengthStreamingMode(bytes.size)
            conn.outputStream.use { os ->
                os.write(bytes)
                os.flush()
            }
            val code = conn.responseCode
            logInfo("SetCloudCodeURL (${if (wantProxy) "proxy" else "direct"}) -> HTTP $code")
            code in 200..299
        } catch (e: Exception) {
            logWarn("SetCloudCodeURL cache invalidation failed: ${e.message}")
            false
        } finally {
            conn?.disconnect()
        }
    }

    /**
     * Triggers an asynchronous `GetUserStatus({forceRefresh:true})` on the local
     * `language_server` so Pure BYOK (`AGY_LLM_GATEWAY_*`) mode re-fetches `/v1/models`
     * or `/v1beta/models` in-place without restarting the core or reloading WebView.
     */
    @JvmStatic
    fun invalidateGatewayModelCacheAsync(context: Context?) {
        if (context == null) return
        val serverUrl = CoreRuntimeState.serverUrl
        val port = CoreRuntimeState.httpsPort
        val csrf = CoreRuntimeState.csrfToken
        if (serverUrl == null || CoreRuntimeState.restarting || port <= 0 || csrf.isNullOrEmpty()) {
            return
        }
        BG_EXECUTOR.execute {
            postForceRefreshUserStatusHttp(port, csrf)
        }
    }

    @JvmStatic
    internal fun postForceRefreshUserStatusHttp(
        port: Int,
        csrf: String?,
    ): Boolean {
        if (port <= 0 || csrf.isNullOrEmpty()) return false
        var conn: HttpURLConnection? = null
        return try {
            val url = URL(
                "http://127.0.0.1:$port/exa.language_server_pb.LanguageServerService/GetUserStatus"
            )
            conn = (url.openConnection(java.net.Proxy.NO_PROXY) as HttpURLConnection).apply {
                requestMethod = "POST"
                connectTimeout = 3000
                readTimeout = 5000
                doOutput = true
                setRequestProperty("Content-Type", "application/json")
                setRequestProperty("Connect-Protocol-Version", "1")
                setRequestProperty("X-Codeium-Csrf-Token", csrf)
            }
            val bytes = """{"forceRefresh":true}""".toByteArray(StandardCharsets.UTF_8)
            conn.setFixedLengthStreamingMode(bytes.size)
            conn.outputStream.use { os ->
                os.write(bytes)
                os.flush()
            }
            val code = conn.responseCode
            logInfo("Gateway GetUserStatus(forceRefresh=true) -> HTTP $code")
            code in 200..299
        } catch (e: Exception) {
            logWarn("Gateway GetUserStatus(forceRefresh=true) failed: ${e.message}")
            false
        } finally {
            conn?.disconnect()
        }
    }

    @JvmStatic
    internal fun postSetCloudCodeUrl(
        port: Int,
        csrf: String?,
        cloudCodeUrl: String,
        wantProxy: Boolean,
        sslFactory: SSLSocketFactory?
    ): Boolean {
        if (sslFactory == null) {
            logWarn("SetCloudCodeURL aborted: pinned SSLSocketFactory unavailable")
            return false
        }
        var conn: HttpsURLConnection? = null
        return try {
            val url = URL(
                "https://127.0.0.1:$port/exa.language_server_pb.LanguageServerService/SetCloudCodeURL"
            )
            conn = (url.openConnection() as HttpsURLConnection).apply {
                sslSocketFactory = sslFactory
                requestMethod = "POST"
                connectTimeout = 3000
                readTimeout = 5000
                doOutput = true
                setRequestProperty("Content-Type", "application/json")
                setRequestProperty("Connect-Protocol-Version", "1")
                setRequestProperty("X-Codeium-Csrf-Token", csrf ?: "")
            }

            val body = JSONObject().put("url", cloudCodeUrl)
            val bytes = body.toString().toByteArray(StandardCharsets.UTF_8)
            conn.setFixedLengthStreamingMode(bytes.size)
            conn.outputStream.use { os ->
                os.write(bytes)
                os.flush()
            }
            val code = conn.responseCode
            logInfo("SetCloudCodeURL (${if (wantProxy) "proxy" else "direct"}) -> HTTP $code")
            code in 200..299
        } catch (e: Exception) {
            logWarn("SetCloudCodeURL cache invalidation failed: ${e.message}")
            false
        } finally {
            conn?.disconnect()
        }
    }

    // -------------------------------------------------------------------------
    // Timeouts, Keepalive & Pre-Header Retry
    // -------------------------------------------------------------------------

    @JvmStatic
    internal fun isStreamingPath(subPath: String?): Boolean {
        if (subPath == null) return false
        return subPath.contains("streamGenerateContent") || subPath.contains("streamProxyCommand")
    }

    @JvmStatic
    internal fun resolveReadTimeoutMs(subPath: String?, forceStream: Boolean): Int {
        if (forceStream || isStreamingPath(subPath)) {
            return STREAM_READ_TIMEOUT_MS
        }
        if (subPath != null && subPath.contains("generateContent")) {
            return GENERATE_READ_TIMEOUT_MS
        }
        return NON_STREAM_READ_TIMEOUT_MS
    }

    /** Applies Linux TCP keepalive & user-timeout options via [TcpKeepAlive.applyLinuxOptions]. */
    @JvmStatic
    internal fun applyLinuxTcpKeepAliveOptions(setter: IntSockOptSetter?): Boolean =
        TcpKeepAlive.applyLinuxOptions(setter)

    @JvmStatic
    internal fun getKeepAliveSslFactory(): SSLSocketFactory {
        val cached = keepAliveSslFactory
        if (cached != null) return cached
        synchronized(this) {
            keepAliveSslFactory?.let { return it }
            val created = KeepAliveSSLSocketFactory(HttpsURLConnection.getDefaultSSLSocketFactory())
            keepAliveSslFactory = created
            return created
        }
    }

    @JvmStatic
    internal fun applyKeepAliveSslFactory(conn: HttpURLConnection?) {
        if (conn is HttpsURLConnection) {
            conn.sslSocketFactory = getKeepAliveSslFactory()
        }
    }

    @JvmStatic
    internal fun isRetryablePreHeaderIoException(t: Throwable?): Boolean {
        var cur = t
        var depth = 0
        while (cur != null && depth++ < 8) {
            if (cur is EOFException || cur is SocketException) {
                return true
            }
            if (cur is SSLException) {
                val msg = cur.message
                if (msg != null) {
                    val lower = msg.lowercase(Locale.US)
                    if (lower.contains("reset") || lower.contains("closed") || lower.contains("eof") ||
                        lower.contains("broken pipe") || lower.contains("abort")
                    ) {
                        return true
                    }
                }
            }
            val msg = cur.message
            if (msg != null) {
                val lower = msg.lowercase(Locale.US)
                if (lower.contains("connection reset") || lower.contains("unexpected end of stream") ||
                    lower.contains("broken pipe") || lower.contains("connection abort") ||
                    lower.contains("eof")
                ) {
                    return true
                }
            }
            cur = cur.cause
        }
        return false
    }

    @JvmStatic
    @Throws(IOException::class)
    internal fun <T> openWithPreHeaderRetry(
        opener: UpstreamAttemptOpener<T>,
        cancelledFlag: AtomicBoolean?
    ): T {
        return try {
            opener.open(false)
        } catch (firstErr: IOException) {
            if ((cancelledFlag != null && cancelledFlag.get()) ||
                !isRetryablePreHeaderIoException(firstErr)
            ) {
                throw firstErr
            }
            logWarn(
                "Pre-header upstream I/O error (${firstErr.message}); retrying once on a fresh connection"
            )
            opener.open(true)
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

    // -------------------------------------------------------------------------
    // Main Proxy Request Entrypoint
    // -------------------------------------------------------------------------

    /**
     * Handles a `/cloudcode/...` HTTP request.
     *
     * @param strictOAuthPassthrough When `true` (used by the Remote Desktop LAN bridge),
     *                               NEVER applies Android's `switchedAccountOverrideId`,
     *                               NEVER replaces Desktop's `Authorization: Bearer` header,
     *                               NEVER rewrites `cloudaicompanionProject`, and NEVER
     *                               mutates [ACCOUNT_CACHE].
     */
    @JvmOverloads
    @JvmStatic
    fun handle(
        context: Context?,
        method: String?,
        fullPath: String?,
        headers: Map<String, String>?,
        rawBody: ByteArray?,
        clientSock: Socket?,
        clientOut: OutputStream,
        strictOAuthPassthrough: Boolean = false
    ) {
        val trackedOut = CommitTrackingOutputStream(clientOut)
        val activeUpstream = AtomicReference<HttpURLConnection?>()
        val clientCancelled = AtomicBoolean(false)
        val streamMetrics = StreamMetrics()
        val effectiveMethod = if (method.isNullOrEmpty()) "POST" else method
        var subPath = fullPath ?: "/"
        var cancelWatcher: ClientDisconnectWatcher? = null
        try {
            val app = context?.applicationContext ?: context
            subPath = if (subPath.startsWith("/cloudcode")) {
                subPath.substring("/cloudcode".length)
            } else {
                subPath
            }
            subPath = stripProxyEpochPrefix(subPath)
            if (subPath.isEmpty()) {
                subPath = "/"
            }

            if (isStreamingPath(subPath)) {
                if (clientSock != null) {
                    try {
                        clientSock.soTimeout = 0
                        clientSock.keepAlive = true
                    } catch (_: Exception) {
                    }
                    try {
                        cancelWatcher = ClientDisconnectWatcher(clientSock.getInputStream()) {
                            clientCancelled.set(true)
                            val c = activeUpstream.getAndSet(null)
                            if (c != null) {
                                try {
                                    c.disconnect()
                                } catch (_: Throwable) {
                                }
                            }
                        }
                    } catch (_: Exception) {
                    }
                }
            } else if (subPath.contains("generateContent") && clientSock != null) {
                try {
                    clientSock.soTimeout = GENERATE_READ_TIMEOUT_MS
                } catch (_: Exception) {
                }
            }

            val plainBody = maybeGunzip(rawBody, headers)
            val bodyStr = if (plainBody != null && plainBody.isNotEmpty()) {
                String(plainBody, StandardCharsets.UTF_8)
            } else {
                ""
            }

            if (subPath.startsWith("/v1internal:fetchAvailableModels")) {
                handleFetchAvailableModels(
                    app, effectiveMethod, subPath, headers, bodyStr, trackedOut,
                    activeUpstream, clientCancelled, strictOAuthPassthrough
                )
                return
            }

            if (subPath.startsWith("/v1internal:streamGenerateContent") ||
                subPath.startsWith("/v1internal:generateContent") ||
                subPath.startsWith("/v1internal:countTokens")
            ) {
                handleModelInference(
                    app, effectiveMethod, subPath, headers, bodyStr, trackedOut,
                    activeUpstream, clientCancelled, streamMetrics, strictOAuthPassthrough
                )
                return
            }

            forwardToGoogleUpstream(
                app, effectiveMethod, subPath, headers, bodyStr, true, trackedOut,
                activeUpstream, clientCancelled, streamMetrics, strictOAuthPassthrough
            )
        } catch (ptl: DecompressedPayloadTooLargeException) {
            if (!trackedOut.isCommitted()) {
                logWarn("CloudCode proxy payload too large (${streamMetrics.formatSummary(subPath)}): ${ptl.message}")
                try {
                    writeHttpJsonError(trackedOut, 413, ptl.message ?: "Payload too large")
                } catch (_: Exception) {
                }
            }
        } catch (e: Exception) {
            if (clientCancelled.get()) {
                logWarn("CloudCode stream cancelled by client (${streamMetrics.formatSummary(subPath)})")
            } else if (!trackedOut.isCommitted()) {
                logWarn(
                    "CloudCode proxy error (${streamMetrics.formatSummary(subPath)}): " +
                        "${e.javaClass.simpleName}: ${e.message}"
                )
                try {
                    writeHttpJsonError(trackedOut, 502, "CloudCode proxy error: ${e.message}")
                } catch (_: Exception) {
                }
            } else {
                // Headers already sent to language_server; never emit a second HTTP/1.1 502
                // status line into an open stream. Closing without 0\r\n\r\n signals clean EOF error.
                logWarn(
                    "CloudCode stream aborted after headers committed (${streamMetrics.formatSummary(subPath)}): " +
                        "${e.javaClass.simpleName}: ${e.message}"
                )
            }
        } catch (err: OutOfMemoryError) {
            handleCriticalResourceError(trackedOut, streamMetrics, subPath, err)
        } catch (err: StackOverflowError) {
            handleCriticalResourceError(trackedOut, streamMetrics, subPath, err)
        } finally {
            cancelWatcher?.stop()
            activeUpstream.set(null)
        }
    }

    private fun handleCriticalResourceError(
        trackedOut: CommitTrackingOutputStream,
        streamMetrics: StreamMetrics,
        subPath: String,
        err: Throwable
    ) {
        logWarn(
            "CloudCode proxy critical error (${streamMetrics.formatSummary(subPath)}): " +
                "${err.javaClass.simpleName}: ${err.message}"
        )
        if (!trackedOut.isCommitted()) {
            try {
                writeHttpJsonError(
                    trackedOut,
                    503,
                    "CloudCode proxy resource limit exceeded: ${err.javaClass.simpleName}"
                )
            } catch (_: Throwable) {
            }
        }
    }

    // -------------------------------------------------------------------------
    // Catalog Injection (/v1internal:fetchAvailableModels)
    // -------------------------------------------------------------------------

    @Throws(Exception::class)
    private fun handleFetchAvailableModels(
        app: Context?,
        method: String,
        subPath: String,
        headers: Map<String, String>?,
        bodyStr: String,
        clientOut: OutputStream,
        activeUpstream: AtomicReference<HttpURLConnection?>,
        clientCancelled: AtomicBoolean,
        strictOAuthPassthrough: Boolean
    ) {
        val resp = executeGoogleRequestWithRetry(
            app, method, subPath, headers, bodyStr,
            activeUpstream, clientCancelled, strictOAuthPassthrough
        )
        if (resp.status !in 200..299) {
            writeRawResponseWithEncoding(clientOut, resp.status, resp.contentType, resp.contentEncoding, resp.bodyBytes)
            return
        }

        val plainResp = if (isGzipped(resp.contentEncoding)) gunzip(resp.bodyBytes) else resp.bodyBytes
        val jsonText = String(plainResp, StandardCharsets.UTF_8)
        val root = try {
            JSONObject(if (jsonText.isEmpty()) "{}" else jsonText)
        } catch (_: Exception) {
            writeRawResponse(clientOut, resp.status, "application/json; charset=utf-8", plainResp)
            return
        }

        injectHybridModelsIntoCatalog(app, root, strictOAuthPassthrough)
        val modified = root.toString().toByteArray(StandardCharsets.UTF_8)
        writeRawResponse(clientOut, 200, "application/json; charset=utf-8", modified)
    }

    private fun injectHybridModelsIntoCatalog(
        app: Context?,
        root: JSONObject,
        strictOAuthPassthrough: Boolean
    ) {
        val orchState = orchestratorStateFor(strictOAuthPassthrough)
        try {
            AiModelManager.ensureHealthLoaded(app)
            val cfg = AiModelManager.getConfig(app)
            // In strict OAuth passthrough (Remote Desktop LAN) the Desktop UI must always see the
            // Android BYOK models, regardless of this device's local `enabled` flag.
            if (!strictOAuthPassthrough && !cfg.optBoolean("enabled", false)) {
                return
            }

            var modelsObj = root.optJSONObject("models")
            if (modelsObj == null) {
                modelsObj = JSONObject()
                root.put("models", modelsObj)
            }

            val sortedIds = HashSet<String>()
            val preSorts = root.optJSONArray("agentModelSorts")
            if (preSorts != null) {
                for (si in 0 until preSorts.length()) {
                    val sObj = preSorts.optJSONObject(si) ?: continue
                    val sGroups = sObj.optJSONArray("groups") ?: continue
                    for (gi in 0 until sGroups.length()) {
                        val gObj = sGroups.optJSONObject(gi) ?: continue
                        val gMids = gObj.optJSONArray("modelIds") ?: continue
                        for (mi in 0 until gMids.length()) {
                            val mid = gMids.optString(mi, "").trim()
                            if (mid.isNotEmpty()) {
                                sortedIds.add(mid)
                            }
                        }
                    }
                }
            }

            val nowMs = System.currentTimeMillis()
            var hasEnabledOrchestrator = false
            var hadNativeOrchestrator = false
            var firstEnabledGoogleModelId: String? = null
            val existingKeys = modelsObj.keys()
            while (existingKeys.hasNext()) {
                val k = existingKeys.next() ?: continue
                val entry = modelsObj.optJSONObject(k)
                val entryDisabled = entry != null && entry.optBoolean("disabled", false)
                if (isOrchestratorModelKey(k)) {
                    if (!entryDisabled && (sortedIds.isEmpty() || sortedIds.contains(k))) {
                        hadNativeOrchestrator = true
                        if (!isCatalogQuotaExhausted(entry, nowMs)) {
                            hasEnabledOrchestrator = true
                        }
                    }
                    continue
                }
                if (!k.startsWith(AiProfileStore.BYOK_MODEL_PREFIX) && !entryDisabled &&
                    !isCatalogQuotaExhausted(entry, nowMs)
                ) {
                    if (firstEnabledGoogleModelId == null) {
                        firstEnabledGoogleModelId = k
                    } else {
                        val kLow = k.lowercase(Locale.US)
                        val curLow = firstEnabledGoogleModelId.lowercase(Locale.US)
                        val curGood = curLow.contains("high") || curLow.contains("medium")
                        val kGood = kLow.contains("high") || kLow.contains("medium")
                        if (!curGood && kGood) {
                            firstEnabledGoogleModelId = k
                        }
                    }
                }
            }
            orchState.hasNativeEnabledOrchestrator = hasEnabledOrchestrator

            val multiMode = cfg.optBoolean("multiProviderMode", false) ||
                "multi" == cfg.optString("activeProvider", "")
            val autoFailover = cfg.optBoolean("autoFailover", true)
            val health = AiProfileHealth.getInstance()

            val profiles = AiModelManager.getUsableProfilesForHybrid(app)
            if (profiles.isEmpty()) {
                return
            }

            val healthyModelIds = HashSet<String>()
            if (multiMode) {
                for (sp in profiles) {
                    if (health.isHardBlocked(sp.id, nowMs)) continue
                    for (mid in sp.enabledModelIds) {
                        if (mid.isNotEmpty()) {
                            healthyModelIds.add(mid.lowercase(Locale.US))
                        }
                    }
                }
            }

            val pending = ArrayList<PendingByokEntry>()
            val activeKeys = LinkedHashSet<String>()
            val maxByokSlots = AiProfileStore.BYOK_PLACEHOLDER_MAX - AiProfileStore.BYOK_PLACEHOLDER_START

            val limitCount = if (!multiMode) 1 else profiles.size
            for (pi in 0 until limitCount) {
                val spec = profiles[pi]
                val rawJson = spec.rawJson ?: continue
                AiModelManager.ensureCapabilitiesSynced(app, spec)

                val isLocal = isLocalProfile(spec)
                val blocked = health.isHardBlocked(spec.id, nowMs)
                val statusCat = if (blocked) health.getState(spec.id).status else ""
                val tag = if (blocked) {
                    if (AiProfileHealth.STATUS_AUTH_ERROR == statusCat) "Auth Err" else "Exhausted"
                } else {
                    if (isLocal) "Local" else "API Key"
                }
                val targetPid = if (!multiMode) AiProfileStore.AUTO_PROFILE_ID else spec.id
                val appendProfTag = multiMode && profiles.size > 1

                val mArr = rawJson.optJSONArray("models") ?: continue
                for (i in 0 until mArr.length()) {
                    if (pending.size >= maxByokSlots) break
                    val m = mArr.optJSONObject(i)
                    if (m == null || !m.optBoolean("enabled", true)) continue
                    val rawId = m.optString("modelId", "").trim()
                    if (rawId.isEmpty()) continue
                    if (multiMode && blocked && autoFailover &&
                        healthyModelIds.contains(rawId.lowercase(Locale.US))
                    ) {
                        continue
                    }
                    var baseDisp = m.optString("displayName", rawId).trim()
                    if (appendProfTag && !baseDisp.contains(spec.name)) {
                        baseDisp = "$baseDisp [${spec.name}]"
                    }
                    val supportsThinking = m.optBoolean("supportsThinking", false)
                    val supportsImages = m.optBoolean("supportsImages", !isLocal)
                    val realMaxTokens = m.optLong("maxTokens", if (isLocal) 8192L else 128000L)
                    val compactLocal = shouldCompactLocalPrompt(spec)
                    val maxTokens = resolveCatalogMaxTokens(realMaxTokens, isLocal, compactLocal)
                    val defaultMaxOut = if (isLocal) {
                        minOf(4096L, maxOf(512L, realMaxTokens / 2L))
                    } else {
                        32768L
                    }
                    val maxOut = m.optLong("maxOutputTokens", defaultMaxOut)

                    val efforts = extractCanonicalEfforts(m)
                    val remainingSlots = maxByokSlots - pending.size
                    if (efforts.size >= 2 && efforts.size <= remainingSlots) {
                        for (ef in efforts) {
                            val efKey = AiProfileStore.makeByokModelKey(targetPid, rawId, ef)
                            val efDisp = "$baseDisp (${AiProfileStore.formatEffortDisplayName(ef)})"
                            val efThink = "none" != ef
                            if (activeKeys.add(efKey)) {
                                pending.add(
                                    PendingByokEntry(
                                        efKey, efDisp, efThink, supportsImages, maxTokens, maxOut, tag, blocked
                                    )
                                )
                            }
                        }
                    } else {
                        val modelKey = AiProfileStore.makeByokModelKey(targetPid, rawId)
                        if (activeKeys.add(modelKey)) {
                            pending.add(
                                PendingByokEntry(
                                    modelKey, baseDisp, supportsThinking, supportsImages, maxTokens, maxOut, tag, blocked
                                )
                            )
                        }
                    }
                }
            }

            val injectedIds = ArrayList<String>()
            for (entry in pending) {
                if (injectedIds.size >= maxByokSlots) break
                val slot = AiModelManager.allocateStableByokSlot(app, entry.modelKey, activeKeys)
                val enumName = "MODEL_PLACEHOLDER_M$slot"
                val info = buildCatalogModelEntry(
                    entry.disp,
                    enumName,
                    entry.supportsThinking,
                    entry.supportsImages,
                    entry.maxTokens,
                    entry.maxOutputTokens,
                    entry.tagTitle,
                    entry.disabled
                )
                modelsObj.put(entry.modelKey, info)
                injectedIds.add(entry.modelKey)
            }

            if (injectedIds.isEmpty()) {
                orchState.syntheticOrchestratorFallbackModel = null
                return
            }

            // Inject a synthetic Orchestrator entry when Google didn't expose an enabled one so
            // accounts without a native Orchestrator can still pair Google Account <-> Custom API Key.
            if (!hasEnabledOrchestrator) {
                val firstByokKey = injectedIds[0]
                val orchKey = "gemini-pro-orchestrator-hybrid"
                val orchEnum = "MODEL_PLACEHOLDER_M${AiProfileStore.BYOK_ORCHESTRATOR_SLOT}"
                val orchInfo = buildCatalogModelEntry(
                    "Orchestrator",
                    orchEnum,
                    true,
                    1048576L,
                    32768L,
                    "Hybrid",
                    false
                )
                modelsObj.put(orchKey, orchInfo)
                injectedIds.add(0, orchKey)
                orchState.syntheticOrchestratorFallbackModel = if (hadNativeOrchestrator) {
                    firstByokKey
                } else if (!firstEnabledGoogleModelId.isNullOrEmpty()) {
                    firstEnabledGoogleModelId
                } else {
                    firstByokKey
                }
            } else {
                orchState.syntheticOrchestratorFallbackModel = null
            }

            // Append injected model IDs into agentModelSorts[0].groups[0].modelIds so UI renders them
            var sorts = root.optJSONArray("agentModelSorts")
            if (sorts == null) {
                sorts = JSONArray()
                root.put("agentModelSorts", sorts)
            }
            var firstSort = sorts.optJSONObject(0)
            if (firstSort == null) {
                firstSort = JSONObject().apply {
                    put("displayName", "Recommended")
                    put("groups", JSONArray())
                }
                sorts.put(firstSort)
            }
            var groups = firstSort.optJSONArray("groups")
            if (groups == null) {
                groups = JSONArray()
                firstSort.put("groups", groups)
            }
            var targetGroup = groups.optJSONObject(0)
            if (targetGroup == null) {
                targetGroup = JSONObject().apply {
                    put("modelIds", JSONArray())
                }
                groups.put(targetGroup)
            }
            var modelIds = targetGroup.optJSONArray("modelIds")
            if (modelIds == null) {
                modelIds = JSONArray()
                targetGroup.put("modelIds", modelIds)
            }
            for (id in injectedIds) {
                modelIds.put(id)
            }
        } catch (e: Exception) {
            logWarn("injectHybridModelsIntoCatalog error: ${e.message}")
        }
    }

    @JvmStatic
    internal fun resolveCatalogMaxTokens(
        modelMaxTokens: Long,
        isLocalProfile: Boolean,
        compactLocalPrompt: Boolean
    ): Long {
        val effective = if (modelMaxTokens > 0L) modelMaxTokens else if (isLocalProfile) 8192L else 128000L
        if (isLocalProfile && compactLocalPrompt && effective < COMPACT_LOCAL_CATALOG_MAX_TOKENS_FLOOR) {
            return COMPACT_LOCAL_CATALOG_MAX_TOKENS_FLOOR
        }
        return effective
    }

    @Throws(Exception::class)
    private fun buildCatalogModelEntry(
        displayName: String,
        modelEnumName: String,
        supportsThinking: Boolean,
        maxTokens: Long,
        maxOutputTokens: Long,
        tagTitle: String?,
        disabled: Boolean
    ): JSONObject = buildCatalogModelEntry(
        displayName, modelEnumName, supportsThinking, true,
        maxTokens, maxOutputTokens, tagTitle, disabled
    )

    @JvmStatic
    @Throws(Exception::class)
    internal fun buildCatalogModelEntry(
        displayName: String,
        modelEnumName: String,
        supportsThinking: Boolean,
        supportsImages: Boolean,
        maxTokens: Long,
        maxOutputTokens: Long,
        tagTitle: String?,
        disabled: Boolean
    ): JSONObject {
        val effectiveMaxTokens = if (maxTokens > 0L) maxTokens else 128000L
        val rawMaxOut = if (maxOutputTokens > 0L) maxOutputTokens else 32768L
        // language_server requires maxOutputTokens <= 40000 (MaxTokenLimit = ctx - 40000 must fit), so hard-cap at 32768.
        val effectiveMaxOut = minOf(minOf(rawMaxOut, effectiveMaxTokens), 32768L)
        val info = JSONObject()
        info.put("displayName", displayName)
        info.put("model", modelEnumName)
        // liblanguage_server utils.GetCheckpointConfig clamps GOOGLE_VERTEX/GOOGLE_GEMINI/ANTHROPIC_VERTEX
        // to 256000 tokens. EVERGREEN falls through to GetDefaultCheckpointConfigForModel (maxTokens - 40000)
        // while still being treated as a Gemini target by IsGeminiTarget/resolveAPIProvider.
        info.put("apiProvider", "API_PROVIDER_GOOGLE_EVERGREEN")
        info.put("modelProvider", "MODEL_PROVIDER_GOOGLE")
        info.put("supportsThinking", supportsThinking)
        info.put("supportsImages", supportsImages)
        info.put("recommended", true)
        if (disabled) {
            info.put("disabled", true)
        }
        info.put("maxTokens", effectiveMaxTokens)
        info.put("maxOutputTokens", effectiveMaxOut)
        if (supportsThinking) {
            val baseBudget = minOf(16384L, maxOf(1024L, effectiveMaxTokens / 4L))
            val maxThinking = maxOf(1L, effectiveMaxOut / 2L)
            info.put("thinkingBudget", minOf(baseBudget, maxThinking))
        }
        if (!tagTitle.isNullOrEmpty()) {
            info.put("tagTitle", tagTitle)
        }
        val quota = JSONObject().put("remainingFraction", if (disabled) 0.0 else 1.0)
        info.put("quotaInfo", quota)

        val mime = JSONObject().apply {
            put("text/plain", true)
            if (supportsImages) {
                put("image/png", true)
                put("image/jpeg", true)
                put("image/webp", true)
                put("application/pdf", true)
            }
        }
        info.put("supportedMimeTypes", mime)
        return info
    }

    // -------------------------------------------------------------------------
    // Model Key Resolution & BYOK Inference Routing
    // -------------------------------------------------------------------------

    @JvmStatic
    internal fun normalizeByokModelKey(model: String?): String {
        if (model == null) return ""
        val m = model.trim()
        val idx = m.indexOf(AiProfileStore.BYOK_MODEL_PREFIX)
        if (idx == 0 || (idx > 0 && m[idx - 1] == '/')) {
            return m.substring(idx)
        }
        return m
    }

    @JvmStatic
    internal fun resolveEffectiveOrchestratorModel(
        model: String?,
        strictOAuthPassthrough: Boolean
    ): String {
        if (model == null) return ""
        val orchState = orchestratorStateFor(strictOAuthPassthrough)
        if ("gemini-pro-orchestrator-hybrid" == model ||
            (!orchState.hasNativeEnabledOrchestrator && isOrchestratorModelKey(model))
        ) {
            val fallback = orchState.syntheticOrchestratorFallbackModel
            if (!fallback.isNullOrEmpty()) {
                return fallback
            }
        }
        return model
    }

    private fun resolveFallbackByokKeyFromConfig(app: Context?): String? {
        if (app == null) return null
        try {
            val profiles = AiModelManager.getUsableProfilesForHybrid(app)
            val multiMode = AiModelManager.isMultiProviderMode(app)
            for (spec in profiles) {
                if (spec.enabledModelIds.isEmpty()) continue
                val targetPid = if (!multiMode) AiProfileStore.AUTO_PROFILE_ID else spec.id
                return AiProfileStore.makeByokModelKey(targetPid, spec.enabledModelIds[0])
            }
        } catch (_: Throwable) {
        }
        return null
    }

    /**
     * Maps a catalog placeholder enum (`MODEL_PLACEHOLDER_M15xx`, as sent by
     * `language_server` for injected BYOK models) back to its `agy-byok::` key.
     * Returns `null` for real Google models and for unknown slots.
     */
    @JvmStatic
    internal fun resolvePlaceholderByokModelKey(app: Context?, model: String?): String? {
        if (app == null) return null
        val slot = parsePlaceholderSlot(model)
        if (slot < 0) return null
        return AiModelManager.resolveByokModelKeyForSlot(app, slot)
    }

    /**
     * Extracts the numeric slot from a catalog placeholder enum (`MODEL_PLACEHOLDER_M15xx`).
     * Returns `-1` for real Google model ids and out-of-range slots.
     */
    @JvmStatic
    internal fun parsePlaceholderSlot(model: String?): Int {
        if (model == null) return -1
        var m = model.trim()
        val slash = m.lastIndexOf('/')
        if (slash >= 0) {
            m = m.substring(slash + 1)
        }
        m = m.uppercase(Locale.US)
        if (!m.startsWith("MODEL_PLACEHOLDER_M")) {
            return -1
        }
        val slot = try {
            m.substring("MODEL_PLACEHOLDER_M".length).trim().toInt()
        } catch (_: Exception) {
            return -1
        }
        if (slot != AiProfileStore.BYOK_ORCHESTRATOR_SLOT &&
            (slot < AiProfileStore.BYOK_PLACEHOLDER_START || slot >= AiProfileStore.BYOK_PLACEHOLDER_MAX)
        ) {
            return -1
        }
        return slot
    }

    @JvmStatic
    internal fun setOrchestratorStateForTest(
        strictOAuthPassthrough: Boolean,
        hasNativeEnabled: Boolean,
        fallbackModel: String?
    ) {
        val orchState = orchestratorStateFor(strictOAuthPassthrough)
        orchState.hasNativeEnabledOrchestrator = hasNativeEnabled
        orchState.syntheticOrchestratorFallbackModel = fallbackModel
    }

    @JvmStatic
    internal fun getOrchestratorStateForTest(strictOAuthPassthrough: Boolean): OrchestratorRoutingState =
        orchestratorStateFor(strictOAuthPassthrough)

    @Throws(Exception::class)
    private fun handleModelInference(
        app: Context?,
        method: String,
        subPath: String,
        headers: Map<String, String>?,
        bodyStrInitial: String,
        clientOut: CommitTrackingOutputStream,
        activeUpstream: AtomicReference<HttpURLConnection?>,
        clientCancelled: AtomicBoolean,
        streamMetrics: StreamMetrics,
        strictOAuthPassthrough: Boolean
    ) {
        var bodyStr = bodyStrInitial
        val reqJson = if (bodyStr.isEmpty()) JSONObject() else JSONObject(bodyStr)
        var isTitleReq = false
        if (!subPath.startsWith("/v1internal:countTokens") && TitleGenOptimizer.rewriteInPlaceIfTitleRequest(reqJson)) {
            isTitleReq = true
            bodyStr = reqJson.toString()
        }
        val originalModel = reqJson.optString("model", "").trim()
        var model = resolveEffectiveOrchestratorModel(
            normalizeByokModelKey(originalModel),
            strictOAuthPassthrough
        )
        val placeholderSlot = parsePlaceholderSlot(model)
        if (placeholderSlot == AiProfileStore.BYOK_ORCHESTRATOR_SLOT) {
            model = resolveEffectiveOrchestratorModel("gemini-pro-orchestrator-hybrid", strictOAuthPassthrough)
        } else if (placeholderSlot >= 0) {
            val placeholderKey = resolvePlaceholderByokModelKey(app, model)
            if (placeholderKey == null) {
                // A BYOK placeholder slot with no live mapping would be forwarded to Google as an
                // unknown model and come back as 404 NOT_FOUND; fail with an actionable error instead.
                writeHttpJsonError(
                    clientOut,
                    400,
                    "Unknown BYOK model slot $model. Re-select the model in the Model Picker."
                )
                return
            }
            model = placeholderKey
        }
        model = normalizeByokModelKey(model)
        if ("gemini-pro-orchestrator-hybrid" == model) {
            val fallbackByok = resolveFallbackByokKeyFromConfig(app)
            if (!fallbackByok.isNullOrEmpty()) {
                model = fallbackByok
            } else {
                writeHttpJsonError(
                    clientOut,
                    400,
                    "Hybrid Orchestrator has no active fallback model. Refresh models or re-select a model in the Model Picker."
                )
                return
            }
        }
        if (model != originalModel && !model.startsWith(AiProfileStore.BYOK_MODEL_PREFIX)) {
            reqJson.put("model", model)
            bodyStr = reqJson.toString()
        }

        if (!isTitleReq && !model.startsWith(AiProfileStore.BYOK_MODEL_PREFIX)) {
            val (isOutRetry, _) = OutputLimitGuard.detectOutputTokenLimitRetry(reqJson)
            if (isOutRetry) {
                val updated = OutputLimitGuard.applyOutputLimitRecoveryReminder(reqJson)
                bodyStr = updated.toString()
            }
        }

        if (model.startsWith(AiProfileStore.BYOK_MODEL_PREFIX)) {
            if (subPath.startsWith("/v1internal:countTokens")) {
                val approxTokens = estimateByokCountTokens(app, model, reqJson)
                val ct = JSONObject().put("totalTokens", approxTokens)
                writeRawResponse(
                    clientOut,
                    200,
                    "application/json; charset=utf-8",
                    ct.toString().toByteArray(StandardCharsets.UTF_8)
                )
                return
            }
            val isStream = subPath.contains("streamGenerateContent")
            proxyByokInference(
                app, model, reqJson, isStream, clientOut, activeUpstream, clientCancelled, streamMetrics,
                isTitleReq = isTitleReq
            )
            return
        }

        forwardToGoogleUpstream(
            app, method, subPath, headers, bodyStr, true, clientOut,
            activeUpstream, clientCancelled, streamMetrics, strictOAuthPassthrough,
            isTitleReq = isTitleReq
        )
    }

    @Throws(Exception::class)
    private fun proxyByokInference(
        app: Context?,
        byokModelKey: String,
        cloudCodeReq: JSONObject,
        isStream: Boolean,
        clientOut: CommitTrackingOutputStream,
        activeUpstream: AtomicReference<HttpURLConnection?>,
        clientCancelled: AtomicBoolean,
        streamMetrics: StreamMetrics,
        isTitleReq: Boolean = false
    ) {
        AiModelManager.ensureHealthLoaded(app)
        val parsed = AiProfileStore.parseByokModelKey(byokModelKey)
        if (parsed == null) {
            writeHttpJsonError(clientOut, 400, "Invalid BYOK model key: $byokModelKey")
            return
        }
        val preferredProfileId = parsed[0]
        val baseModelId = parsed[1]

        val cfg = AiModelManager.getConfig(app)
        val allSpecs = AiProfileStore.extractSpecs(cfg)
        val activeProfileId = cfg.optString("activeProfileId", "")
        val autoFailover = cfg.optBoolean("autoFailover", true)
        val cooldownMs = maxOf(
            30L,
            cfg.optLong("failoverCooldownSeconds", AiProfileStore.DEFAULT_COOLDOWN_SECONDS.toLong())
        ) * 1000L

        val health = AiProfileHealth.getInstance()
        val nowMs = System.currentTimeMillis()
        val usable = AiModelManager.filterUsableSpecs(allSpecs)
        val chain = selectByokCandidateChain(
            allSpecs, activeProfileId, preferredProfileId, autoFailover, health, nowMs
        )
        val explicitLocalHf = LOCAL_HF_PROFILE_ID == preferredProfileId

        if (chain.isEmpty()) {
            val errStatus = if (usable.isEmpty()) 400 else 429
            writeHttpJsonError(
                clientOut,
                errStatus,
                AiModelManager.buildExhaustedPoolErrorMessage(usable, health, nowMs)
            )
            return
        }

        val innerGeminiReq = cloudCodeReq.optJSONObject("request") ?: cloudCodeReq
        val loopInfo = GeminiWireTranslator.detectRepeatedInvalidToolCallLoop(innerGeminiReq)
        if (loopInfo != null) {
            logWarn(
                "BYOK loop guard aborted repeated invalid tool call '${loopInfo.toolName}' " +
                    "(${loopInfo.consecutiveCount}x consecutive) on model=$byokModelKey"
            )
            writeHttpJsonError(
                clientOut,
                400,
                "BYOK loop guard stopped repeated invalid tool call '${loopInfo.toolName}' " +
                    "(${loopInfo.consecutiveCount} consecutive identical failures). " +
                    "Last error: ${loopInfo.errorSnippet}. " +
                    "Switch executor model, run /compact, or start a new conversation."
            )
            return
        }
        if (!explicitLocalHf && GoByokSidecar.isRunning()) {
            if (GoByokSidecar.forwardInference(
                    byokModelKey,
                    cloudCodeReq,
                    isStream,
                    clientOut,
                    activeUpstream,
                    clientCancelled
                )
            ) {
                return
            }
        }
        val primary = chain[0]
        val configuredActive = findSpecById(allSpecs, activeProfileId)
        val requestedEffort = AiProfileStore.parseByokModelEffort(byokModelKey)
        val requestedIsReasoning = (requestedEffort.isNotEmpty() && "none" != requestedEffort) ||
            AiProfileStore.isReasoningModelId(baseModelId)
        val failureSummary = StringBuilder()
        var lastReason = ""
        var lastStatus = 502
        var hardBlockedAny = false

        for (i in chain.indices) {
            val cand = chain[i]
            var actualModelId = AiProfileStore.resolveModelForProfile(
                cand, baseModelId, primary.providerId, requestedIsReasoning
            )
            var candEfforts = findModelSupportedEfforts(cand, actualModelId)
            var effectiveEffort = AiProfileStore.clampEffortForSupported(requestedEffort, candEfforts)
            var attemptGeminiReq = innerGeminiReq
            var titleFallbackModel = ""
            if (isTitleReq) {
                val cheaperModel = pickCheaperTitleModel(cand, actualModelId)
                if (cheaperModel.isNotEmpty()) {
                    titleFallbackModel = actualModelId
                    actualModelId = cheaperModel
                    candEfforts = findModelSupportedEfforts(cand, actualModelId)
                }
                effectiveEffort = if (candEfforts != null) {
                    AiProfileStore.clampEffortForSupported("none", candEfforts)
                } else ""
                attemptGeminiReq = capTitleGenMaxOutputTokens(innerGeminiReq, 512)
            }
            if (!isTitleReq && !isLocalProfile(cand)) {
                val (isOutRetry, retriesLeft) = OutputLimitGuard.detectOutputTokenLimitRetry(innerGeminiReq)
                if (isOutRetry) {
                    effectiveEffort = OutputLimitGuard.stepDownEffortForOutputRetry(
                        effectiveEffort, retriesLeft, candEfforts
                    )
                    attemptGeminiReq = OutputLimitGuard.applyOutputLimitRecoveryReminder(attemptGeminiReq)
                }
                val learnedCap = OutputLimitGuard.getLearnedCap(cand.id, actualModelId)
                val effMaxOut = OutputLimitGuard.resolveEffectiveOutboundMaxTokens(
                    cand, actualModelId, attemptGeminiReq, learnedCap
                )
                if (effMaxOut > 0) {
                    val cloned = JSONObject(attemptGeminiReq.toString())
                    val gcKey = if (cloned.has("generation_config") && !cloned.has("generationConfig")) {
                        "generation_config"
                    } else "generationConfig"
                    val gc = cloned.optJSONObject(gcKey) ?: JSONObject().also { cloned.put(gcKey, it) }
                    if (gcKey == "generation_config") gc.put("max_output_tokens", effMaxOut)
                    else gc.put("maxOutputTokens", effMaxOut)
                    attemptGeminiReq = cloned
                }
            }

            val poolName = if (explicitLocalHf || isLocalProfile(cand)) "local" else "byok"
            val acctLabel = cand.name.ifBlank { cand.providerId.ifBlank { "Custom API Key" } }
            val telCap = AiTelemetryStore.CaptureOutputStream(clientOut, isStream)
            val attemptOut = CommitTrackingOutputStream(telCap)
            var res = executeByokAttempt(
                app, cand, actualModelId, effectiveEffort, attemptGeminiReq, isStream, cooldownMs,
                attemptOut, activeUpstream, clientCancelled, streamMetrics,
                isTitleReq = isTitleReq
            )
            if (isTitleReq && !attemptOut.isCommitted() && res.outcome == AttemptOutcome.TERMINAL_ERROR && titleFallbackModel.isNotEmpty()) {
                val fbEfforts = findModelSupportedEfforts(cand, titleFallbackModel)
                val fbEffort = if (fbEfforts != null) {
                    AiProfileStore.clampEffortForSupported("none", fbEfforts)
                } else ""
                res = executeByokAttempt(
                    app, cand, titleFallbackModel, fbEffort, attemptGeminiReq, isStream, cooldownMs,
                    attemptOut, activeUpstream, clientCancelled, streamMetrics,
                    isTitleReq = isTitleReq
                )
                if (res.outcome == AttemptOutcome.SUCCEEDED) {
                    actualModelId = titleFallbackModel
                    effectiveEffort = fbEffort
                }
            }
            // Retry transient upstream 5xx/529 once on current candidate before failing over (and retry 429 only on final candidate).
            val canRetryTransient = !attemptOut.isCommitted() &&
                isTransientRetryableAttempt(res) &&
                clientCancelled?.get() != true &&
                (res.httpStatus != 429 || i == chain.lastIndex)
            if (canRetryTransient) {
                val backoffMs = computeTransientRetryBackoffMs(res)
                if (sleepCancelAware(backoffMs, clientCancelled)) {
                    res = executeByokAttempt(
                        app, cand, actualModelId, effectiveEffort, attemptGeminiReq, isStream, cooldownMs,
                        attemptOut, activeUpstream, clientCancelled, streamMetrics,
                        isTitleReq = isTitleReq
                    )
                }
            }
            val recStatus = if (res.outcome == AttemptOutcome.SUCCEEDED) 200 else res.httpStatus
            val errSnip = if (res.outcome != AttemptOutcome.SUCCEEDED) {
                res.decision?.shortReason ?: res.errorBody
            } else {
                ""
            }
            telCap.finish(
                app,
                AiTelemetryStore.Record(
                    modelId = actualModelId,
                    modelLabel = actualModelId,
                    provider = cand.providerId,
                    accountId = "$poolName:${cand.id}",
                    accountLabel = acctLabel,
                    pool = poolName,
                    isHybrid = AiModelManager.isOrchestratorModelId(byokModelKey),
                    status = recStatus,
                    retryCount = i,
                    errorSnippet = errSnip,
                ),
            )
            if (res.outcome == AttemptOutcome.SUCCEEDED) {
                health.recordSuccess(cand.id, System.currentTimeMillis())
                val isAutoSelection = preferredProfileId.isEmpty() || AiProfileStore.AUTO_PROFILE_ID == preferredProfileId
                if (!explicitLocalHf && (i > 0 || (isAutoSelection && cand.id != activeProfileId))) {
                    val fromSpec = if (i > 0) primary else configuredActive
                    val reason = if (lastReason.isNotEmpty()) {
                        lastReason
                    } else {
                        "Previous active profile exhausted/blocked"
                    }
                    AiModelManager.promoteActiveProfileOnFailover(app, fromSpec, cand, reason, actualModelId)
                }
                if (hardBlockedAny) {
                    scheduleDebouncedCatalogInvalidation(app)
                }
                return
            }
            if (res.outcome == AttemptOutcome.COMMITTED_ERROR) {
                // Response headers already hit the wire (or client cancelled); never fail over
                // to a second profile or append a second HTTP response to the open stream.
                return
            }
            if (res.outcome == AttemptOutcome.TERMINAL_ERROR) {
                if (!clientOut.isCommitted()) {
                    writeRawResponse(
                        clientOut,
                        res.httpStatus,
                        res.contentType,
                        res.errorBody.toByteArray(StandardCharsets.UTF_8)
                    )
                }
                return
            }
            if (res.decision != null) {
                health.recordFailure(cand.id, res.decision, System.currentTimeMillis())
                lastReason = res.decision.shortReason ?: "HTTP ${res.httpStatus}"
                if (AiProfileHealth.STATUS_EXHAUSTED == res.decision.category ||
                    AiProfileHealth.STATUS_AUTH_ERROR == res.decision.category
                ) {
                    hardBlockedAny = true
                }
            } else {
                lastReason = "HTTP ${res.httpStatus}"
            }
            if (res.httpStatus > 0) lastStatus = res.httpStatus
            if (failureSummary.isNotEmpty()) failureSummary.append("; ")
            failureSummary.append(cand.name).append(": ").append(lastReason)
        }

        if (hardBlockedAny) {
            scheduleDebouncedCatalogInvalidation(app)
        }
        if (!clientOut.isCommitted()) {
            writeHttpJsonError(
                clientOut,
                lastStatus,
                "All ${chain.size} BYOK profile(s) failed: $failureSummary"
            )
        }
    }

    /**
     * Estimates tokens for `/v1internal:countTokens` on BYOK requests, always stripping
     * base64 image payloads and applying compacted-local scaling for compacted local models so
     * the context meter never falsely spikes to 100%.
     */
    @JvmStatic
    internal fun estimateByokCountTokens(
        app: Context?,
        byokModelKey: String?,
        reqJson: JSONObject?
    ): Int {
        if (reqJson == null) return 1
        val parsed = AiProfileStore.parseByokModelKey(byokModelKey)
        var isCompactedLocal = false
        var localCtx = 8192
        if (parsed != null) {
            val pid = parsed[0]
            val mid = parsed[1]
            if (LOCAL_HF_PROFILE_ID == pid) {
                isCompactedLocal = true
                val loader = localModelLoader
                if (loader != null) {
                    try {
                        val live = loader.getEffectiveContextTokens(mid)
                        if (live > 0) localCtx = live
                    } catch (_: Throwable) {
                    }
                }
            }
            if (app != null) {
                try {
                    val cfg = AiModelManager.getConfig(app)
                    val allSpecs = AiProfileStore.extractSpecs(cfg)
                    val spec = if (pid.isEmpty() || AiProfileStore.AUTO_PROFILE_ID == pid) {
                        AiProfileStore.selectFirstHealthyProfile(
                            AiModelManager.filterUsableSpecs(allSpecs),
                            cfg.optString("activeProfileId", ""),
                            AiProfileHealth.getInstance(),
                            System.currentTimeMillis()
                        )
                    } else {
                        findSpecById(allSpecs, pid)
                    }
                    if (spec != null) {
                        isCompactedLocal = isLocalProfile(spec) && shouldCompactLocalPrompt(spec)
                        if (isCompactedLocal) {
                            localCtx = resolveLiveLocalContextTokens(app, spec, mid, localModelLoader)
                        }
                    }
                } catch (_: Throwable) {
                }
            }
        }
        return if (isCompactedLocal) {
            GeminiWireTranslator.estimateCompactedLocalGeminiTokens(reqJson, localCtx)
        } else {
            GeminiWireTranslator.estimatePromptTokens(reqJson)
        }
    }

    private fun byokModelCostTier(modelId: String?): Int {
        var m = modelId?.trim()?.lowercase(Locale.US) ?: return 2
        val slash = m.lastIndexOf('/')
        if (slash >= 0) m = m.substring(slash + 1)
        if (m.isEmpty()) return 2
        for (cheap in listOf("flash-lite", "nano", "haiku", "mini", "lite")) {
            if (m.contains(cheap)) return 0
        }
        for (heavy in listOf("reasoner", "thinking", "-r1", "pro", "opus", "max")) {
            if (m.contains(heavy)) return 2
        }
        for (fast in listOf("flash", "small", "fast")) {
            if (m.contains(fast)) return 1
        }
        return 2
    }

    private fun byokModelVendorPrefix(modelId: String?): String {
        val m = modelId?.trim()?.lowercase(Locale.US) ?: return ""
        val slash = m.lastIndexOf('/')
        return if (slash > 0) m.substring(0, slash) else ""
    }

    @JvmStatic
    internal fun pickCheaperTitleModel(cand: AiProfileStore.ProfileSpec?, currentModelId: String): String {
        if (cand == null || isLocalProfile(cand)) return ""
        if (byokModelCostTier(currentModelId) < 2) return ""
        val curTrim = currentModelId.trim()
        val curVendor = byokModelVendorPrefix(curTrim)
        var bestTier = 2
        var bestSameVendor = false
        var bestId = ""
        for (rawMid in cand.enabledModelIds) {
            val mid = rawMid.trim()
            if (mid.isEmpty() || mid == curTrim) continue
            val tier = byokModelCostTier(mid)
            if (tier >= 2) continue
            val sameVendor = curVendor.isNotEmpty() && byokModelVendorPrefix(mid) == curVendor
            if (tier < bestTier || (tier == bestTier && sameVendor && !bestSameVendor)) {
                bestTier = tier
                bestSameVendor = sameVendor
                bestId = mid
            }
        }
        return bestId
    }

    internal fun isTransientRetryableAttempt(res: ByokAttemptResult): Boolean {
        if (res.outcome != AttemptOutcome.FAILOVER_RETRYABLE) return false
        return when (res.httpStatus) {
            500, 502, 503, 504, 529 -> true
            429 -> {
                val dec = res.decision ?: return false
                !dec.permanent && dec.category != AiProfileHealth.STATUS_EXHAUSTED && dec.cooldownMs <= 30000L
            }
            else -> false
        }
    }

    internal fun computeTransientRetryBackoffMs(res: ByokAttemptResult): Long {
        val ra = res.retryAfter?.trim().orEmpty()
        if (ra.isNotEmpty()) {
            val secs = ra.toIntOrNull()
            if (secs != null && secs in 1..5) return secs * 1000L
        }
        val cd = res.decision?.cooldownMs ?: 0L
        if (cd > 0L && cd < 2000L) return maxOf(250L, cd)
        return 750L
    }

    private fun sleepCancelAware(totalMs: Long, clientCancelled: AtomicBoolean?): Boolean {
        var remaining = totalMs
        while (remaining > 0L) {
            if (clientCancelled?.get() == true) return false
            val step = minOf(remaining, 50L)
            try {
                Thread.sleep(step)
            } catch (_: InterruptedException) {
                Thread.currentThread().interrupt()
                return false
            }
            remaining -= step
        }
        return clientCancelled?.get() != true
    }

    /**
     * Builds the failover candidate chain for BYOK inference, strictly isolating explicit
     * `local-huggingface` requests so they NEVER silently fail over to cloud API profiles.
     */
    @JvmStatic
    internal fun selectByokCandidateChain(
        allSpecs: List<AiProfileStore.ProfileSpec>?,
        activeProfileId: String?,
        preferredProfileId: String?,
        autoFailover: Boolean,
        health: AiProfileHealth?,
        nowMs: Long
    ): List<AiProfileStore.ProfileSpec> {
        if (LOCAL_HF_PROFILE_ID == preferredProfileId) {
            val localSpec = findSpecById(allSpecs, LOCAL_HF_PROFILE_ID)
            return if (localSpec != null && localSpec.enabled) {
                Collections.singletonList(localSpec)
            } else {
                Collections.emptyList()
            }
        }
        return AiProfileStore.buildCandidateChain(
            allSpecs, activeProfileId, preferredProfileId, null, autoFailover, health, nowMs
        )
    }

    private fun findSpecById(
        list: List<AiProfileStore.ProfileSpec>?,
        id: String?
    ): AiProfileStore.ProfileSpec? {
        if (list == null || id.isNullOrEmpty()) return null
        for (s in list) {
            if (id == s.id) return s
        }
        return null
    }

    private fun scheduleDebouncedCatalogInvalidation(app: Context?) {
        val now = System.currentTimeMillis()
        if (now - lastCatalogInvalidationMs < 10_000L) {
            return
        }
        lastCatalogInvalidationMs = now
        BG_EXECUTOR.execute {
            try {
                invalidateCoreCaches(app)
            } catch (_: Throwable) {
            }
        }
    }

    private fun extractCanonicalEfforts(modelJson: JSONObject?): List<String> {
        return AiProfileStore.extractCanonicalEfforts(modelJson)
    }

    private fun findModelSupportedEfforts(
        spec: AiProfileStore.ProfileSpec?,
        modelId: String?
    ): List<String>? {
        return AiProfileStore.findModelSupportedEfforts(spec, modelId)
    }

    private fun capTitleGenMaxOutputTokens(req: JSONObject, maxCap: Int): JSONObject {
        if (maxCap <= 0) return req
        val cloned = JSONObject()
        val keys = req.keys()
        while (keys.hasNext()) {
            val k = keys.next()
            cloned.put(k, req.opt(k))
        }
        val cfgKey = if (cloned.has("generation_config") && !cloned.has("generationConfig")) {
            "generation_config"
        } else {
            "generationConfig"
        }
        val vsrc = cloned.optJSONObject(cfgKey)
        val genCfg = if (vsrc != null) {
            val copy = JSONObject()
            val cks = vsrc.keys()
            while (cks.hasNext()) {
                val ck = cks.next()
                copy.put(ck, vsrc.opt(ck))
            }
            copy
        } else {
            JSONObject()
        }
        cloned.put(cfgKey, genCfg)
        val key = if (cfgKey == "generation_config") "max_output_tokens" else "maxOutputTokens"
        val cur = genCfg.optInt(key, 0)
        if (cur <= 0 || cur > maxCap) {
            genCfg.put(key, maxCap)
        }
        return cloned
    }

    private fun deriveConversationCacheSessionKey(geminiReq: JSONObject): String {
        val md = java.security.MessageDigest.getInstance("SHA-256")
        try {
            val sysInst = geminiReq.optJSONObject("systemInstruction") ?: geminiReq.optJSONObject("system_instruction")
            if (sysInst != null) {
                val sysParts = sysInst.optJSONArray("parts")
                if (sysParts != null) {
                    val sb = StringBuilder()
                    for (k in 0 until sysParts.length()) {
                        val p = sysParts.optJSONObject(k) ?: continue
                        if (p.optBoolean("thought", false)) continue
                        val t = if (p.isNull("text")) "" else p.optString("text", "")
                        if (t.isNotEmpty()) {
                            if (sb.isNotEmpty()) sb.append('\n')
                            sb.append(t)
                        }
                    }
                    val rawSys = sb.toString()
                    val cleanSys = rawSys
                        .replace(Regex("<ADDITIONAL_METADATA>[\\s\\S]*?</ADDITIONAL_METADATA>"), "")
                        .replace(Regex("<EPHEMERAL_MESSAGE>[\\s\\S]*?</EPHEMERAL_MESSAGE>"), "")
                        .replace(Regex("The current local time is:[^\\n]*"), "")
                        .trim()
                    md.update(cleanSys.toByteArray(StandardCharsets.UTF_8))
                }
            }
            val contents = geminiReq.optJSONArray("contents")
            if (contents != null) {
                for (i in 0 until contents.length()) {
                    val turn = contents.optJSONObject(i) ?: continue
                    val parts = turn.optJSONArray("parts") ?: continue
                    for (j in 0 until parts.length()) {
                        val p = parts.optJSONObject(j) ?: continue
                        if (p.optJSONObject("functionResponse") != null || p.optJSONObject("function_response") != null) continue
                        val txt = if (p.isNull("text")) "" else p.optString("text", "")
                        if (txt.isNotEmpty()) {
                            md.update(txt.toByteArray(StandardCharsets.UTF_8))
                            md.update(0.toByte())
                            val digest = md.digest()
                            val sb = StringBuilder(digest.size * 2)
                            for (b in digest) {
                                sb.append(String.format(Locale.US, "%02x", b.toInt() and 0xff))
                            }
                            return sb.toString()
                        }
                    }
                }
            }
        } catch (_: Throwable) {
            return ""
        }
        return ""
    }

    @JvmStatic
    internal fun buildLoaderFailureErrorJson(modelId: String?): String {
        val safeModelId = modelId ?: ""
        return try {
            JSONObject()
                .put("error", "Local model loader failed to load $safeModelId")
                .toString()
        } catch (_: Exception) {
            "{\"error\":\"Local model loader failed to load model\"}"
        }
    }

    private fun findModelEntry(spec: AiProfileStore.ProfileSpec?, modelId: String?): JSONObject? {
        val rawJson = spec?.rawJson ?: return null
        if (modelId.isNullOrEmpty()) return null
        val mArr = rawJson.optJSONArray("models") ?: return null
        for (i in 0 until mArr.length()) {
            val m = mArr.optJSONObject(i)
            if (m != null && modelId.equals(m.optString("modelId", "").trim(), ignoreCase = true)) {
                return m
            }
        }
        return null
    }

    @JvmStatic
    internal fun resolveModelSupportsImages(spec: AiProfileStore.ProfileSpec?, modelId: String?): Boolean {
        val isLocal = isLocalProfile(spec)
        val m = findModelEntry(spec, modelId)
        if (m != null && m.has("supportsImages")) {
            return m.optBoolean("supportsImages", !isLocal)
        }
        return !isLocal
    }

    @JvmStatic
    internal fun resolveModelSupportsThinking(
        spec: AiProfileStore.ProfileSpec?,
        modelId: String?,
        effectiveEffort: String?
    ): Boolean {
        if (!effectiveEffort.isNullOrEmpty() && "none" != effectiveEffort) {
            return true
        }
        val m = findModelEntry(spec, modelId)
        if (m != null && m.has("supportsThinking")) {
            return m.optBoolean("supportsThinking", false)
        }
        return !isLocalProfile(spec)
    }

    @JvmStatic
    internal fun resolveLiveLocalContextTokens(
        app: Context?,
        cand: AiProfileStore.ProfileSpec?,
        actualModelId: String?,
        loader: LocalModelLoader?
    ): Int {
        if (loader != null) {
            try {
                val live = loader.getEffectiveContextTokens(actualModelId)
                if (live > 0) return live
            } catch (_: Throwable) {
            }
        }
        if (app != null && cand != null && cand.id.isNotEmpty()) {
            try {
                val freshCfg = AiModelManager.getConfig(app)
                val freshSpec = findSpecById(AiProfileStore.extractSpecs(freshCfg), cand.id)
                val freshEntry = findModelEntry(freshSpec, actualModelId)
                if (freshEntry != null) {
                    val freshCtx = freshEntry.optLong("maxTokens", 0L)
                    if (freshCtx > 0L) {
                        return minOf(Int.MAX_VALUE.toLong(), freshCtx).toInt()
                    }
                }
            } catch (_: Throwable) {
            }
        }
        val entry = findModelEntry(cand, actualModelId)
        val ctx = entry?.optLong("maxTokens", 8192L) ?: 8192L
        return minOf(Int.MAX_VALUE.toLong(), if (ctx > 0L) ctx else 8192L).toInt()
    }

    @JvmOverloads
    @JvmStatic
    internal fun clampLocalMaxTokens(
        oaiReq: JSONObject?,
        spec: AiProfileStore.ProfileSpec?,
        modelId: String?,
        liveContextTokens: Int = 0
    ) {
        if (oaiReq == null || !oaiReq.has("max_tokens") || spec == null) {
            return
        }
        if (!isLocalProfile(spec)) {
            return
        }
        val requested = oaiReq.optInt("max_tokens", 0)
        if (requested <= 0) {
            return
        }
        val m = findModelEntry(spec, modelId)
        var ctx = if (liveContextTokens > 0) {
            liveContextTokens.toLong()
        } else {
            m?.optLong("maxTokens", 8192L) ?: 8192L
        }
        if (ctx <= 0L) ctx = 8192L
        val maxOut = m?.optLong("maxOutputTokens", 0L) ?: 0L
        val cap = if (maxOut > 0L) minOf(maxOut, ctx) else ctx
        if (cap > 0L && requested > cap) {
            try {
                oaiReq.put("max_tokens", minOf(Int.MAX_VALUE.toLong(), cap).toInt())
            } catch (_: Exception) {
            }
        }
    }

    @JvmOverloads
    @JvmStatic
    internal fun executeByokAttempt(
        app: Context?,
        cand: AiProfileStore.ProfileSpec,
        actualModelId: String,
        effectiveEffort: String?,
        innerGeminiReq: JSONObject,
        isStream: Boolean,
        cooldownMs: Long,
        clientOut: CommitTrackingOutputStream,
        activeUpstream: AtomicReference<HttpURLConnection?>?,
        clientCancelled: AtomicBoolean?,
        streamMetrics: StreamMetrics?,
        nativeGenAi: Boolean = false,
        isTitleReq: Boolean = false
    ): ByokAttemptResult {
        var conn: HttpURLConnection? = null
        val isManagedLocal = isManagedLocalProfile(cand)
        val isLocal = isLocalProfile(cand)
        val compactLocal = shouldCompactLocalPrompt(cand)
        val activeLoader = if (isManagedLocal) localModelLoader else null
        var requestGuardActive = false
        try {
            if (activeLoader != null) {
                activeLoader.beginRequest()
                requestGuardActive = true
            }
            val proto = cand.wireProtocol
            val targetUrl: String
            val outboundReq: JSONObject
            var outBytes: ByteArray
            var liveLocalCtx = 8192

            if ("commandcode" == proto) {
                val rawBase = if (cand.baseUrl.isEmpty()) "https://api.commandcode.ai" else cand.baseUrl
                val cleanBase = AiProfileStore.trimTrailingSlashes(rawBase)
                targetUrl = if (cleanBase.lowercase(Locale.US).endsWith("/v1/generate")) {
                    cleanBase
                } else {
                    "$cleanBase/v1/generate"
                }
                val ccReq = GeminiWireTranslator.geminiToCommandCodeRequest(
                    innerGeminiReq, actualModelId, effectiveEffort
                )
                outboundReq = ccReq
                outBytes = ccReq.toString().toByteArray(StandardCharsets.UTF_8)
            } else if ("openai_responses" == proto) {
                targetUrl = AiModelManager.resolveOpenAiResponsesUrl(cand.baseUrl)
                val oaiReq = GeminiWireTranslator.geminiToOpenAiRequest(
                    innerGeminiReq, actualModelId, cand.rawJson, true, effectiveEffort, cand.providerId
                )
                GeminiWireTranslator.sanitizeOpenAiMessages(oaiReq)
                val sessionKey = deriveConversationCacheSessionKey(innerGeminiReq)
                val respReq = OpenAiResponsesTranslator.openAiChatToResponsesRequest(oaiReq, actualModelId, sessionKey)
                outboundReq = respReq
                outBytes = respReq.toString().toByteArray(StandardCharsets.UTF_8)
            } else if ("genai" == proto) {
                var baseUrl = if (cand.baseUrl.isEmpty()) {
                    "https://generativelanguage.googleapis.com"
                } else {
                    cand.baseUrl
                }
                if (baseUrl.endsWith("/v1beta")) {
                    baseUrl = baseUrl.substring(0, baseUrl.length - "/v1beta".length)
                }
                val action = if (isStream) "streamGenerateContent?alt=sse" else "generateContent"
                targetUrl = "$baseUrl/v1beta/models/$actualModelId:$action"
                var genReq = innerGeminiReq
                val effNorm = AiProfileStore.normalizeEffortValue(effectiveEffort)
                if (effNorm.isNotEmpty()) {
                    genReq = JSONObject()
                    val topKeys = innerGeminiReq.keys()
                    while (topKeys.hasNext()) {
                        val k = topKeys.next()
                        genReq.put(k, innerGeminiReq.opt(k))
                    }
                    val cfgKey = if (genReq.has("generation_config") && !genReq.has("generationConfig")) {
                        "generation_config"
                    } else {
                        "generationConfig"
                    }
                    val origCfg = genReq.optJSONObject(cfgKey)
                    val genCfg = JSONObject()
                    if (origCfg != null) {
                        val cfgKeys = origCfg.keys()
                        while (cfgKeys.hasNext()) {
                            val k = cfgKeys.next()
                            genCfg.put(k, origCfg.opt(k))
                        }
                    }
                    genReq.put(cfgKey, genCfg)
                    val origThink = genCfg.optJSONObject("thinkingConfig")
                    val thinkCfg = JSONObject()
                    if (origThink != null) {
                        val thinkKeys = origThink.keys()
                        while (thinkKeys.hasNext()) {
                            val k = thinkKeys.next()
                            thinkCfg.put(k, origThink.opt(k))
                        }
                    }
                    genCfg.put("thinkingConfig", thinkCfg)
                    var mNorm = actualModelId.trim().lowercase(Locale.US)
                    val slash = mNorm.lastIndexOf('/')
                    if (slash >= 0) mNorm = mNorm.substring(slash + 1)
                    if (mNorm.startsWith("gemini-3")) {
                        val level = GeminiWireTranslator.mapEffortToGeminiLevel(effNorm).ifEmpty { "LOW" }
                        thinkCfg.put("thinkingLevel", level)
                        thinkCfg.remove("thinkingBudget")
                    } else if (mNorm.contains("gemini-2.5-pro") && "none" == effNorm) {
                        thinkCfg.put("thinkingBudget", 128)
                    } else if ("none" == effNorm) {
                        thinkCfg.put("thinkingBudget", 0)
                    } else {
                        val budget = GeminiWireTranslator.mapEffortToAnthropicBudget(effNorm, 65536)
                        if (budget > 0) {
                            thinkCfg.put("thinkingBudget", budget)
                        }
                    }
                }
                outboundReq = genReq
                outBytes = genReq.toString().toByteArray(StandardCharsets.UTF_8)
            } else if ("openai_responses" == proto) {
                val oaiResp = OpenAiResponsesTranslator.collectResponsesSseToOpenAiChat(activeConn.inputStream, actualModelId)
                val supportsThinking = resolveModelSupportsThinking(cand, actualModelId, effectiveEffort)
                if (isStream) {
                    val msg = oaiResp.optJSONArray("choices")?.optJSONObject(0)?.optJSONObject("message")
                    val supportsThinking = resolveModelSupportsThinking(cand, actualModelId, effectiveEffort)
                    val cc = GeminiWireTranslator.convertOpenAiJsonToCloudCode(oaiResp, approxPromptTokens, supportsThinking)
                    val payload = if (nativeGenAi) (cc.optJSONObject("response") ?: cc) else cc
                    val ss = payload.toString().toByteArray(StandardCharsets.UTF_8)
                    if (nativeGenAi) {
                        writeRawResponse(clientOut, 200, "application/json; charset=utf-8", ss)
                    } else {
                        val events = "data: ${payload}\n\ndata: [DONE]\n\n".toByteArray(StandardCharsets.UTF_8)
                        writeRawResponse(clientOut, 200, "text/event-stream; charset=utf-8", events)
                    }
                    val _unusedMsg = msg
                } else {
                    val cc = GeminiWireTranslator.convertOpenAiJsonToCloudCode(oaiResp, approxPromptTokens, supportsThinking)
                    val payload = if (nativeGenAi) (cc.optJSONObject("response") ?: cc) else cc
                    val payloadBytes = if (isTitleReq) {
                        TitleGenOptimizer.sanitizeGeminiResponseJson(
                            payload.toString().toByteArray(StandardCharsets.UTF_8)
                        ) ?: payload.toString().toByteArray(StandardCharsets.UTF_8)
                    } else {
                        payload.toString().toByteArray(StandardCharsets.UTF_8)
                    }
                    writeRawResponse(clientOut, 200, "application/json; charset=utf-8", payloadBytes)
                }
            } else if ("anthropic" == proto) {
                val baseUrl = if (cand.baseUrl.isEmpty()) "https://api.anthropic.com/v1" else cand.baseUrl
                targetUrl = AiModelManager.resolveAnthropicMessagesUrl(baseUrl)
                val anthReq = GeminiWireTranslator.geminiToAnthropicRequest(
                    innerGeminiReq, actualModelId, cand.rawJson, isStream, effectiveEffort
                )
                outboundReq = anthReq
                outBytes = anthReq.toString().toByteArray(StandardCharsets.UTF_8)
            } else {
                if (activeLoader != null && !activeLoader.ensureLoaded(app, actualModelId, 90000)) {
                    val errBody = buildLoaderFailureErrorJson(actualModelId)
                    return ByokAttemptResult(
                        AttemptOutcome.FAILOVER_RETRYABLE,
                        AiProfileHealth.classifyHttpFailure(503, errBody, null, cooldownMs),
                        503,
                        "application/json; charset=utf-8",
                        errBody
                    )
                }
                targetUrl = AiModelManager.resolveOpenAiChatUrl(cand.baseUrl, cand.providerId, proto)
                val oaiReq = GeminiWireTranslator.geminiToOpenAiRequest(
                    innerGeminiReq, actualModelId, cand.rawJson, isStream, effectiveEffort, cand.providerId
                )
                GeminiWireTranslator.sanitizeOpenAiMessages(oaiReq)
                if (!resolveModelSupportsImages(cand, actualModelId)) {
                    GeminiWireTranslator.stripUnsupportedMediaForTextOnlyModel(oaiReq)
                }
                liveLocalCtx = if (isLocal) {
                    resolveLiveLocalContextTokens(app, cand, actualModelId, activeLoader)
                } else {
                    8192
                }
                clampLocalMaxTokens(oaiReq, cand, actualModelId, if (isLocal) liveLocalCtx else 0)
                if (compactLocal) {
                    GeminiWireTranslator.compactOpenAiRequestForLocal(
                        oaiReq,
                        resolveMaxLocalTools(cand),
                        liveLocalCtx
                    )
                }
                outboundReq = oaiReq
                outBytes = oaiReq.toString().toByteArray(StandardCharsets.UTF_8)
            }

			val effectiveApiKey = if ("xai".equals(cand.providerId, ignoreCase = true)) {
                val (freshKey, refreshErr) = com.paragrav.oauth.XaiAuthManager.ensureFreshAccessToken(app, cand)
                if (refreshErr != null) {
                    val errBody = JSONObject().put("error", JSONObject().put("message", refreshErr).put("code", 401)).toString()
                    return ByokAttemptResult(
                        AttemptOutcome.TERMINAL_ERROR,
                        null,
                        401,
                        "application/json; charset=utf-8",
                        errBody
                    )
                }
                freshKey
            } else if ("chatgpt".equals(cand.providerId, ignoreCase = true)) {
                val (freshKey, refreshErr) = com.paragrav.oauth.ChatGptAuthManager.ensureFreshAccessToken(app, cand)
                if (refreshErr != null) {
                    val errBody = JSONObject().put("error", JSONObject().put("message", refreshErr).put("code", 401)).toString()
                    return ByokAttemptResult(
                        AttemptOutcome.TERMINAL_ERROR,
                        null,
                        401,
                        "application/json; charset=utf-8",
                        errBody
                    )
                }
                freshKey
            } else {
                cand.apiKey
            }

            val canAdaptiveLocalRetry = "genai" != proto && "anthropic" != proto && "commandcode" != proto && isLocal
            var localOverflowRetried = false
            var outputCapRetriesUsed = 0
            val maxAttempts = (if (canAdaptiveLocalRetry) 2 else 1) + (if (!isLocal) 2 else 0)
            var currentLocalCtxBudget = liveLocalCtx
            for (localAttempt in 0 until maxAttempts) {
                val c = (URL(targetUrl).openConnection() as HttpURLConnection)
                conn = c
                applyKeepAliveSslFactory(c)
                activeUpstream?.set(c)
                if (clientCancelled != null && clientCancelled.get()) {
                    return ByokAttemptResult(AttemptOutcome.COMMITTED_ERROR, null, 0, "", "")
                }
                c.requestMethod = "POST"
                c.doOutput = true
                c.setFixedLengthStreamingMode(outBytes.size)
                c.connectTimeout = CONNECT_TIMEOUT_MS
                c.readTimeout = if (isStream) STREAM_READ_TIMEOUT_MS else GENERATE_READ_TIMEOUT_MS
                c.setRequestProperty("Content-Type", "application/json; charset=utf-8")
                c.setRequestProperty("User-Agent", "Paragrav-Android/2.0")
                c.setRequestProperty("Accept", if (isStream) "text/event-stream" else "application/json")
                c.setRequestProperty("Accept-Encoding", "identity")

                if (AiModelManager.isOpenCodeHostUrl(targetUrl)) {
                    val sessionKey = deriveConversationCacheSessionKey(innerGeminiReq)
                    AiModelManager.applyOpenCodeCompatHeadersForSession(c, cand.apiKey, sessionKey)
                }

                if ("commandcode" == proto) {
                    c.setRequestProperty("User-Agent", "cli")
                    c.setRequestProperty("x-command-code-version", "1.99.0")
                    c.setRequestProperty("x-cli-environment", "production")
                    c.setRequestProperty("x-cli-surface", "desktop")
                    c.setRequestProperty("x-cli-surface-version", "0.2.8")
                    if (cand.apiKey.isNotEmpty()) {
                        c.setRequestProperty("Authorization", "Bearer ${cand.apiKey}")
                    }
                } else if ("openai_responses" == proto) {
                    c.setRequestProperty("Accept", "text/event-stream")
                    if (effectiveApiKey.isNotEmpty()) {
                        c.setRequestProperty("Authorization", "Bearer $effectiveApiKey")
                    }
                } else if ("genai" == proto) {
                    if (cand.apiKey.isNotEmpty()) {
                        c.setRequestProperty("x-goog-api-key", cand.apiKey)
                    }
                } else if ("openai_responses" == proto) {
                val oaiResp = OpenAiResponsesTranslator.collectResponsesSseToOpenAiChat(activeConn.inputStream, actualModelId)
                val supportsThinking = resolveModelSupportsThinking(cand, actualModelId, effectiveEffort)
                if (isStream) {
                    val msg = oaiResp.optJSONArray("choices")?.optJSONObject(0)?.optJSONObject("message")
                    val supportsThinking = resolveModelSupportsThinking(cand, actualModelId, effectiveEffort)
                    val cc = GeminiWireTranslator.convertOpenAiJsonToCloudCode(oaiResp, approxPromptTokens, supportsThinking)
                    val payload = if (nativeGenAi) (cc.optJSONObject("response") ?: cc) else cc
                    val ss = payload.toString().toByteArray(StandardCharsets.UTF_8)
                    if (nativeGenAi) {
                        writeRawResponse(clientOut, 200, "application/json; charset=utf-8", ss)
                    } else {
                        val events = "data: ${payload}\n\ndata: [DONE]\n\n".toByteArray(StandardCharsets.UTF_8)
                        writeRawResponse(clientOut, 200, "text/event-stream; charset=utf-8", events)
                    }
                    val _unusedMsg = msg
                } else {
                    val cc = GeminiWireTranslator.convertOpenAiJsonToCloudCode(oaiResp, approxPromptTokens, supportsThinking)
                    val payload = if (nativeGenAi) (cc.optJSONObject("response") ?: cc) else cc
                    val payloadBytes = if (isTitleReq) {
                        TitleGenOptimizer.sanitizeGeminiResponseJson(
                            payload.toString().toByteArray(StandardCharsets.UTF_8)
                        ) ?: payload.toString().toByteArray(StandardCharsets.UTF_8)
                    } else {
                        payload.toString().toByteArray(StandardCharsets.UTF_8)
                    }
                    writeRawResponse(clientOut, 200, "application/json; charset=utf-8", payloadBytes)
                }
            } else if ("anthropic" == proto) {
                    c.setRequestProperty("anthropic-version", "2023-06-01")
                    if (cand.apiKey.isNotEmpty()) {
                        c.setRequestProperty("x-api-key", cand.apiKey)
                        if (!targetUrl.contains("api.anthropic.com")) {
                            c.setRequestProperty("Authorization", "Bearer ${cand.apiKey}")
                        }
                    }
                } else if (effectiveApiKey.isNotEmpty()) {
                    c.setRequestProperty("Authorization", "Bearer $effectiveApiKey")
                    if ("openrouter" == cand.providerId) {
                        c.setRequestProperty("HTTP-Referer", "https://paragrav.app")
                        c.setRequestProperty("X-Title", "Paragrav Android")
                    }
                }

                val ch = cand.rawJson?.optJSONObject("customHeaders")
                if (ch != null) {
                    val it = ch.keys()
                    while (it.hasNext()) {
                        val k = it.next()
                        val v = ch.optString(k, "").trim()
                        if (k.trim().isNotEmpty() && v.isNotEmpty()) {
                            c.setRequestProperty(k.trim(), v)
                        }
                    }
                }

                c.outputStream.use { os ->
                    os.write(outBytes)
                    os.flush()
                }

                val status = c.responseCode
                if (status !in 200..299) {
                    val errBody = readUtf8(c.errorStream)
                    if (canAdaptiveLocalRetry && !localOverflowRetried && localAttempt == 0) {
                        val overflow = parseContextOverflowError(status, errBody)
                        if (overflow != null) {
                            localOverflowRetried = true
                            activeUpstream?.compareAndSet(c, null)
                            c.disconnect()
                            conn = null
                            val retryCtx = computeTighterRetryContextBudget(overflow, currentLocalCtxBudget)
                            currentLocalCtxBudget = retryCtx
                            logWarn(
                                "Local upstream HTTP 400 context overflow (n_ctx=${overflow.nCtx}" +
                                    ", n_prompt=${overflow.nPromptTokens}); retrying once with tightened budget=$retryCtx"
                            )
                            clampLocalMaxTokens(outboundReq, cand, actualModelId, retryCtx)
                            GeminiWireTranslator.compactOpenAiRequestForLocal(
                                outboundReq,
                                resolveMaxLocalTools(cand),
                                retryCtx
                            )
                            outBytes = outboundReq.toString().toByteArray(StandardCharsets.UTF_8)
                            continue
                        }
                    }
                    if (!isLocal && outputCapRetriesUsed < 2) {
                        var curCap = OutputLimitGuard.currentMaxOutputTokens(proto, outboundReq)
                        if (curCap <= 0) curCap = OutputLimitGuard.DEFAULT_CLOUD_MAX_OUTPUT_TOKENS
                        val newCap = OutputLimitGuard.parseMaxOutputTokensLimitError(status, errBody, curCap)
                        if (newCap > 0) {
                            outputCapRetriesUsed++
                            OutputLimitGuard.recordCap(cand.id, actualModelId, newCap)
                            if (OutputLimitGuard.applyMaxTokensToPayload(proto, outboundReq, newCap)) {
                                activeUpstream?.compareAndSet(c, null)
                                c.disconnect()
                                conn = null
                                outBytes = outboundReq.toString().toByteArray(StandardCharsets.UTF_8)
                                logWarn(
                                    "BYOK outbound max output tokens rejected by upstream (HTTP $status, ${cand.id}/$actualModelId); " +
                                        "retrying with $newCap ($outputCapRetriesUsed/2)"
                                )
                                continue
                            }
                        }
                    }
                    val retryAfter = c.getHeaderField("Retry-After")
                    val decision = AiProfileHealth.classifyHttpFailure(status, errBody, retryAfter, cooldownMs)
                    if (decision.shouldFailover && !isManagedLocal) {
                        return ByokAttemptResult(
                            AttemptOutcome.FAILOVER_RETRYABLE,
                            decision,
                            status,
                            "application/json; charset=utf-8",
                            errBody,
                            retryAfter
                        )
                    }
                    return ByokAttemptResult(
                        AttemptOutcome.TERMINAL_ERROR,
                        null,
                        status,
                        "application/json; charset=utf-8",
                        errBody
                    )
                }
                break
            }

            val activeConn = conn!!
            val approxPromptTokens = GeminiWireTranslator.estimatePromptTokens(outboundReq)
            fun replayOrRawStream(
                needsCleanup: Boolean = true,
                translate: (java.io.InputStream, OutputStream) -> Unit
            ) {
                val (prefix, eof) = TitleGenOptimizer.readBoundedPrefix(activeConn.inputStream)
                if (eof) {
                    val fullStream = java.io.ByteArrayInputStream(prefix)
                    val bufOut = java.io.ByteArrayOutputStream()
                    if (needsCleanup) {
                        fullStream.use { inp -> translate(inp, bufOut) }
                    } else {
                        translate(fullStream, bufOut)
                    }
                    val rawOut = bufOut.toByteArray()
                    val sanitizedHttp = TitleGenOptimizer.decodeRawHttpResponseAndSanitize(rawOut, isStream = true)
                    if (sanitizedHttp != null) {
                        clientOut.write(sanitizedHttp)
                    } else {
                        clientOut.write(rawOut)
                    }
                    clientOut.flush()
                } else {
                    val fullStream = java.io.SequenceInputStream(
                        java.io.ByteArrayInputStream(prefix), activeConn.inputStream
                    )
                    translate(fullStream, clientOut)
                }
            }
            if ("commandcode" == proto) {
                if (isStream) {
                    if (isTitleReq) {
                        replayOrRawStream { inp, out -> GeminiWireTranslator.streamCommandCodeNdjsonToCloudCode(inp, out, streamMetrics, approxPromptTokens, nativeGenAi) }
                    } else {
                        GeminiWireTranslator.streamCommandCodeNdjsonToCloudCode(
                            activeConn.inputStream, clientOut, streamMetrics, approxPromptTokens, nativeGenAi
                        )
                    }
                } else {
                    val body = readUtf8(activeConn.inputStream)
                    val cc = GeminiWireTranslator.convertCommandCodeNdjsonToCloudCode(body, approxPromptTokens)
                    val payload = if (nativeGenAi) (cc.optJSONObject("response") ?: cc) else cc
                    val payloadBytes = if (isTitleReq) {
                        TitleGenOptimizer.sanitizeGeminiResponseJson(
                            payload.toString().toByteArray(StandardCharsets.UTF_8)
                        ) ?: payload.toString().toByteArray(StandardCharsets.UTF_8)
                    } else {
                        payload.toString().toByteArray(StandardCharsets.UTF_8)
                    }
                    writeRawResponse(
                        clientOut,
                        200,
                        "application/json; charset=utf-8",
                        payloadBytes
                    )
                }
            } else if ("genai" == proto) {
                if (isStream) {
                    if (isTitleReq) {
                        replayOrRawStream(needsCleanup = false) { inp, out -> GeminiWireTranslator.wrapGenAiSseToCloudCode(inp, out, streamMetrics, nativeGenAi) }
                    } else {
                        GeminiWireTranslator.wrapGenAiSseToCloudCode(activeConn.inputStream, clientOut, streamMetrics, nativeGenAi)
                    }
                } else {
                    val body = readUtf8(activeConn.inputStream)
                    val payload = if (nativeGenAi) {
                        body.ifEmpty { "{}" }
                    } else {
                        JSONObject().put("response", JSONObject(if (body.isEmpty()) "{}" else body)).toString()
                    }
                    val payloadBytes = if (isTitleReq) {
                        TitleGenOptimizer.sanitizeGeminiResponseJson(
                            payload.toByteArray(StandardCharsets.UTF_8)
                        ) ?: payload.toByteArray(StandardCharsets.UTF_8)
                    } else {
                        payload.toByteArray(StandardCharsets.UTF_8)
                    }
                    writeRawResponse(
                        clientOut,
                        200,
                        "application/json; charset=utf-8",
                        payloadBytes
                    )
                }
            } else if ("openai_responses" == proto) {
                val oaiResp = OpenAiResponsesTranslator.collectResponsesSseToOpenAiChat(activeConn.inputStream, actualModelId)
                val supportsThinking = resolveModelSupportsThinking(cand, actualModelId, effectiveEffort)
                if (isStream) {
                    val msg = oaiResp.optJSONArray("choices")?.optJSONObject(0)?.optJSONObject("message")
                    val supportsThinking = resolveModelSupportsThinking(cand, actualModelId, effectiveEffort)
                    val cc = GeminiWireTranslator.convertOpenAiJsonToCloudCode(oaiResp, approxPromptTokens, supportsThinking)
                    val payload = if (nativeGenAi) (cc.optJSONObject("response") ?: cc) else cc
                    val ss = payload.toString().toByteArray(StandardCharsets.UTF_8)
                    if (nativeGenAi) {
                        writeRawResponse(clientOut, 200, "application/json; charset=utf-8", ss)
                    } else {
                        val events = "data: ${payload}\n\ndata: [DONE]\n\n".toByteArray(StandardCharsets.UTF_8)
                        writeRawResponse(clientOut, 200, "text/event-stream; charset=utf-8", events)
                    }
                    val _unusedMsg = msg
                } else {
                    val cc = GeminiWireTranslator.convertOpenAiJsonToCloudCode(oaiResp, approxPromptTokens, supportsThinking)
                    val payload = if (nativeGenAi) (cc.optJSONObject("response") ?: cc) else cc
                    val payloadBytes = if (isTitleReq) {
                        TitleGenOptimizer.sanitizeGeminiResponseJson(
                            payload.toString().toByteArray(StandardCharsets.UTF_8)
                        ) ?: payload.toString().toByteArray(StandardCharsets.UTF_8)
                    } else {
                        payload.toString().toByteArray(StandardCharsets.UTF_8)
                    }
                    writeRawResponse(clientOut, 200, "application/json; charset=utf-8", payloadBytes)
                }
            } else if ("anthropic" == proto) {
                if (isStream) {
                    if (isTitleReq) {
                        replayOrRawStream { inp, out -> GeminiWireTranslator.streamAnthropicSseToCloudCode(inp, out, streamMetrics, approxPromptTokens, nativeGenAi) }
                    } else {
                        GeminiWireTranslator.streamAnthropicSseToCloudCode(
                            activeConn.inputStream, clientOut, streamMetrics, approxPromptTokens, nativeGenAi
                        )
                    }
                } else {
                    val body = readUtf8(activeConn.inputStream)
                    val cc = GeminiWireTranslator.convertAnthropicJsonToCloudCode(
                        JSONObject(if (body.isEmpty()) "{}" else body),
                        approxPromptTokens
                    )
                    val payload = if (nativeGenAi) (cc.optJSONObject("response") ?: cc) else cc
                    val payloadBytes = if (isTitleReq) {
                        TitleGenOptimizer.sanitizeGeminiResponseJson(
                            payload.toString().toByteArray(StandardCharsets.UTF_8)
                        ) ?: payload.toString().toByteArray(StandardCharsets.UTF_8)
                    } else {
                        payload.toString().toByteArray(StandardCharsets.UTF_8)
                    }
                    writeRawResponse(
                        clientOut,
                        200,
                        "application/json; charset=utf-8",
                        payloadBytes
                    )
                }
            } else {
                val supportsThinking = resolveModelSupportsThinking(cand, actualModelId, effectiveEffort)
                if (isStream) {
                    if (isTitleReq) {
                        replayOrRawStream { inp, out -> GeminiWireTranslator.streamOpenAiSseToCloudCode(inp, out, streamMetrics, approxPromptTokens, supportsThinking, nativeGenAi) }
                    } else {
                        GeminiWireTranslator.streamOpenAiSseToCloudCode(
                            activeConn.inputStream, clientOut, streamMetrics, approxPromptTokens, supportsThinking, nativeGenAi
                        )
                    }
                } else {
                    val body = readUtf8(activeConn.inputStream)
                    val cc = GeminiWireTranslator.convertOpenAiJsonToCloudCode(
                        JSONObject(if (body.isEmpty()) "{}" else body),
                        approxPromptTokens,
                        supportsThinking
                    )
                    val payload = if (nativeGenAi) (cc.optJSONObject("response") ?: cc) else cc
                    val payloadBytes = if (isTitleReq) {
                        TitleGenOptimizer.sanitizeGeminiResponseJson(
                            payload.toString().toByteArray(StandardCharsets.UTF_8)
                        ) ?: payload.toString().toByteArray(StandardCharsets.UTF_8)
                    } else {
                        payload.toString().toByteArray(StandardCharsets.UTF_8)
                    }
                    writeRawResponse(
                        clientOut,
                        200,
                        "application/json; charset=utf-8",
                        payloadBytes
                    )
                }
            }
            return ByokAttemptResult(AttemptOutcome.SUCCEEDED, null, 200, "", "")
        } catch (err: OutOfMemoryError) {
            return handleByokAttemptCriticalError(cand, clientOut, err)
        } catch (err: StackOverflowError) {
            return handleByokAttemptCriticalError(cand, clientOut, err)
        } catch (e: Exception) {
            val metricsSummary = streamMetrics?.formatSummary(actualModelId) ?: "subPath=$actualModelId"
            if (clientCancelled != null && clientCancelled.get()) {
                logWarn("BYOK stream cancelled by client (profile=${cand.name} $metricsSummary)")
                return ByokAttemptResult(AttemptOutcome.COMMITTED_ERROR, null, 0, "", "")
            }
            if (clientOut.isCommitted()) {
                logWarn(
                    "BYOK stream aborted after headers committed (profile=${cand.name} $metricsSummary): " +
                        "${e.javaClass.simpleName}: ${e.message}"
                )
                return ByokAttemptResult(AttemptOutcome.COMMITTED_ERROR, null, 0, "", "")
            }
            val decision = AiProfileHealth.classifyNetworkFailure(e, cooldownMs)
            return ByokAttemptResult(
                AttemptOutcome.FAILOVER_RETRYABLE,
                decision,
                502,
                "application/json; charset=utf-8",
                ""
            )
        } finally {
            if (conn != null) {
                activeUpstream?.compareAndSet(conn, null)
                conn.disconnect()
            }
            if (requestGuardActive && activeLoader != null) {
                try {
                    activeLoader.endRequest()
                } catch (_: Throwable) {
                }
            }
        }
    }

    private fun handleByokAttemptCriticalError(
        cand: AiProfileStore.ProfileSpec,
        clientOut: CommitTrackingOutputStream,
        err: Throwable
    ): ByokAttemptResult {
        logWarn("BYOK attempt critical error (profile=${cand.name}): ${err.javaClass.simpleName}: ${err.message}")
        if (clientOut.isCommitted()) {
            return ByokAttemptResult(AttemptOutcome.COMMITTED_ERROR, null, 0, "", "")
        }
        return ByokAttemptResult(
            AttemptOutcome.TERMINAL_ERROR,
            null,
            503,
            "application/json; charset=utf-8",
            "{\"error\":{\"message\":\"Proxy resource limit exceeded (${err.javaClass.simpleName})\",\"code\":503}}"
        )
    }

    // -------------------------------------------------------------------------
    // Google CloudCode Upstream Forwarding & Token/Project Injection
    // -------------------------------------------------------------------------

    @JvmStatic
    internal fun shouldRejectMissingOverrideToken(
        hasOverride: Boolean,
        overrideAccessToken: String?
    ): Boolean = hasOverride && (overrideAccessToken == null || overrideAccessToken.trim().isEmpty())

    @Throws(IOException::class)
    private fun openGoogleHostAndReadStatus(
        host: String,
        method: String,
        subPath: String,
        headers: Map<String, String>?,
        bodyStr: String,
        accessToken: String,
        strictOAuthPassthrough: Boolean,
        activeUpstream: AtomicReference<HttpURLConnection?>?,
        clientCancelled: AtomicBoolean?
    ): OpenedGoogleConn {
        return openWithPreHeaderRetry(
            UpstreamAttemptOpener { forceFreshConnection ->
                val c = openGoogleConnectionToHost(
                    host, method, subPath, headers, bodyStr, accessToken,
                    strictOAuthPassthrough, forceFreshConnection, activeUpstream, clientCancelled
                )
                try {
                    val code = c.responseCode
                    OpenedGoogleConn(c, code)
                } catch (e: IOException) {
                    activeUpstream?.compareAndSet(c, null)
                    c.disconnect()
                    throw e
                }
            },
            clientCancelled
        )
    }

    @Throws(IOException::class)
    private fun openGoogleUpstream(
        app: Context?,
        method: String,
        subPath: String,
        headers: Map<String, String>?,
        bodyStr: String,
        activeUpstream: AtomicReference<HttpURLConnection?>?,
        clientCancelled: AtomicBoolean?,
        strictOAuthPassthrough: Boolean
    ): UpstreamConnectionResult {
        val overrideId = if (strictOAuthPassthrough) null else switchedAccountOverrideId
        val hasOverride = shouldApplySwitchedAccountOverride(strictOAuthPassthrough, overrideId)
        val active = if (hasOverride) {
            GoogleAccountManager.getAccountCopyById(app, overrideId)
                ?: GoogleAccountManager.getActiveAccountCopy(app)
        } else {
            null
        }
        val firstTokenRes = if (hasOverride && active != null) {
            resolveAccessToken(app, active, false)
        } else {
            AccessTokenResolution("", 200, "")
        }
        var token = firstTokenRes.token
        if (!strictOAuthPassthrough && shouldRejectMissingOverrideToken(hasOverride, token)) {
            val errStatus = if (firstTokenRes.httpStatus in 400..599) firstTokenRes.httpStatus else 401
            val errMsg = firstTokenRes.errorMessage.ifEmpty {
                "Active Google account OAuth token unavailable; please sign in again"
            }
            logWarn(
                "Refusing upstream call without active override token (account=" +
                    "${active?.id ?: overrideId}, status=$errStatus) for $subPath"
            )
            return UpstreamConnectionResult(
                null,
                errStatus,
                active,
                errMsg
            )
        }

        var projectId = if (hasOverride && active != null) getCachedProjectId(active.id) else ""
        if (hasOverride && active != null && projectId.isEmpty() && !subPath.contains("loadCodeAssist")) {
            projectId = resolveProjectId(app, active.id, token)
        }
        var preparedBody = maybeRewriteProjectInJson(bodyStr, projectId, subPath, strictOAuthPassthrough)

        var opened = openGoogleHostAndReadStatus(
            CLOUDCODE_HOSTS[0], method, subPath, headers, preparedBody, token,
            strictOAuthPassthrough, activeUpstream, clientCancelled
        )
        var conn = opened.conn
        var status = opened.status
        if (status == 401 && hasOverride && active != null) {
            activeUpstream?.compareAndSet(conn, null)
            conn.disconnect()
            val rejectedToken = token
            val retryTokenRes = resolveAccessToken(app, active, true, rejectedToken)
            token = retryTokenRes.token
            if (shouldRejectMissingOverrideToken(true, token)) {
                val errStatus = if (retryTokenRes.httpStatus in 400..599) retryTokenRes.httpStatus else 401
                val errMsg = retryTokenRes.errorMessage.ifEmpty {
                    "Active Google account OAuth token expired; please sign in again"
                }
                return UpstreamConnectionResult(
                    null,
                    errStatus,
                    active,
                    errMsg
                )
            }
            if (projectId.isEmpty() && !subPath.contains("loadCodeAssist")) {
                projectId = resolveProjectId(app, active.id, token)
                preparedBody = maybeRewriteProjectInJson(bodyStr, projectId, subPath, false)
            }
            opened = openGoogleHostAndReadStatus(
                CLOUDCODE_HOSTS[0], method, subPath, headers, preparedBody, token,
                strictOAuthPassthrough, activeUpstream, clientCancelled
            )
            conn = opened.conn
            status = opened.status
        }
        if ((status == 404 || status >= 500) && CLOUDCODE_HOSTS.size > 1 &&
            (clientCancelled == null || !clientCancelled.get())
        ) {
            activeUpstream?.compareAndSet(conn, null)
            conn.disconnect()
            opened = openGoogleHostAndReadStatus(
                CLOUDCODE_HOSTS[1], method, subPath, headers, preparedBody, token,
                strictOAuthPassthrough, activeUpstream, clientCancelled
            )
            conn = opened.conn
            status = opened.status
        }
        return UpstreamConnectionResult(conn, status, if (strictOAuthPassthrough) null else active, "")
    }

    // -------------------------------------------------------------------------
    // Chunked & Raw HTTP Response Writers
    // -------------------------------------------------------------------------

    @JvmStatic
    @Throws(IOException::class)
    internal fun writeHttpChunk(out: OutputStream, data: ByteArray?, off: Int, len: Int) {
        if (data == null || len <= 0) return
        out.write((java.lang.Integer.toHexString(len) + "\r\n").toByteArray(StandardCharsets.US_ASCII))
        out.write(data, off, len)
        out.write(CRLF_BYTES)
        out.flush()
    }

    @JvmStatic
    @Throws(IOException::class)
    internal fun writeHttpChunk(out: OutputStream, data: ByteArray?) {
        if (data != null && data.isNotEmpty()) {
            writeHttpChunk(out, data, 0, data.size)
        }
    }

    @JvmStatic
    @Throws(IOException::class)
    internal fun writeHttpChunkTerminator(out: OutputStream) {
        out.write(CHUNK_TERMINATOR_BYTES)
        out.flush()
    }

    @JvmOverloads
    @JvmStatic
    @Throws(IOException::class)
    internal fun writeChunkedStreamResponse(
        status: Int,
        contentType: String?,
        contentEncoding: String?,
        upstreamIn: InputStream?,
        clientOut: OutputStream,
        metrics: StreamMetrics? = null,
        telemetry: AiTelemetryStore.CaptureOutputStream? = null
    ) {
        val ct = if (contentType.isNullOrEmpty()) "application/json; charset=utf-8" else contentType
        val sb = StringBuilder(192)
            .append("HTTP/1.1 ").append(status).append(' ')
            .append(if (status < 400) "OK" else "Error").append("\r\n")
            .append("Content-Type: ").append(ct).append("\r\n")
        if (!contentEncoding.isNullOrEmpty()) {
            sb.append("Content-Encoding: ").append(contentEncoding).append("\r\n")
        }
        sb.append("Transfer-Encoding: chunked\r\n")
            .append("Cache-Control: no-cache\r\n")
            .append("Connection: close\r\n\r\n")
        clientOut.write(sb.toString().toByteArray(StandardCharsets.UTF_8))
        clientOut.flush()
        metrics?.markActivity()
        if (upstreamIn != null) {
            val buf = ByteArray(IO_BUF_SIZE)
            val gzipBuffer = if (telemetry != null && isGzipped(contentEncoding)) {
                ByteArrayOutputStream(IO_BUF_SIZE)
            } else {
                null
            }
            while (true) {
                val n = upstreamIn.read(buf)
                if (n == -1) break
                if (n == 0) continue
                if (gzipBuffer != null) {
                    if (gzipBuffer.size() < 2 * 1024 * 1024) {
                        gzipBuffer.write(buf, 0, minOf(n, 2 * 1024 * 1024 - gzipBuffer.size()))
                    }
                } else {
                    telemetry?.observeRaw(buf, 0, n)
                }
                writeHttpChunk(clientOut, buf, 0, n)
                metrics?.recordChunk(n)
            }
            if (gzipBuffer != null && gzipBuffer.size() > 0) {
                try {
                    val plain = gunzip(gzipBuffer.toByteArray())
                    telemetry?.observeRaw(plain, 0, plain.size)
                } catch (_: Throwable) {
                }
            }
        }
        // Emit terminating chunk strictly on clean EOF so mid-stream upstream aborts
        // surface as io.ErrUnexpectedEOF rather than truncated-but-200-complete SSE.
        writeHttpChunkTerminator(clientOut)
    }

    @Throws(Exception::class)
    private fun forwardToGoogleUpstream(
        app: Context?,
        method: String,
        subPath: String,
        headers: Map<String, String>?,
        bodyStr: String,
        allowStream: Boolean,
        clientOut: OutputStream,
        activeUpstream: AtomicReference<HttpURLConnection?>,
        clientCancelled: AtomicBoolean,
        streamMetrics: StreamMetrics,
        strictOAuthPassthrough: Boolean,
        isTitleReq: Boolean = false
    ) {
        val trackTelemetry = subPath.startsWith("/v1internal:generateContent") ||
            subPath.startsWith("/v1internal:streamGenerateContent")
        val dnsStartMs = if (trackTelemetry) System.currentTimeMillis() else 0L
        val reqModel = if (trackTelemetry) {
            try {
                val root = JSONObject(bodyStr)
                root.optString("model").ifBlank {
                    root.optJSONObject("request")?.optString("model") ?: ""
                }
            } catch (_: Exception) {
                ""
            }
        } else {
            ""
        }
        val up = openGoogleUpstream(
            app, method, subPath, headers, bodyStr, activeUpstream, clientCancelled, strictOAuthPassthrough
        )
        val dnsAuthMs = if (trackTelemetry) (System.currentTimeMillis() - dnsStartMs).coerceAtLeast(0L) else 0L
        val conn = up.conn
        if (conn == null) {
            if (trackTelemetry) {
                AiTelemetryStore.record(
                    app,
                    AiTelemetryStore.Record(
                        modelId = reqModel.ifBlank { "unknown" },
                        modelLabel = reqModel.ifBlank { "Google Model" },
                        provider = "google",
                        accountId = "google:${up.activeAccount?.id ?: "active"}",
                        accountLabel = up.activeAccount?.email?.ifBlank { null } ?: "Google Account",
                        pool = "google",
                        status = up.status,
                        dnsAuthMs = dnsAuthMs,
                        totalLatencyMs = dnsAuthMs,
                        errorSnippet = up.errorMessage,
                    ),
                )
            }
            writeHttpJsonError(clientOut, up.status, up.errorMessage)
            return
        }
        val status = up.status
        val active = up.activeAccount

        try {
            var ct = conn.contentType
            if (ct.isNullOrEmpty()) ct = "application/json; charset=utf-8"
            val ce = conn.contentEncoding

            val streamIn = if (status in 200..399) conn.inputStream else conn.errorStream
            val isLoadCodeAssist = subPath.contains("loadCodeAssist") && status in 200..299
            val bodyless = "HEAD".equals(method, ignoreCase = true) || status == 204 || status == 304
            val isStream = allowStream && !bodyless && (
                ct.lowercase(Locale.US).contains("text/event-stream") ||
                    subPath.contains("streamGenerateContent") ||
                    subPath.contains("streamProxyCommand")
                )

            if (isTitleReq && status in 200..299) {
                if (isStream && !isLoadCodeAssist) {
                    val telCap = if (trackTelemetry) {
                        AiTelemetryStore.CaptureOutputStream(
                            clientOut,
                            isStream = true,
                            startMsOverride = dnsStartMs,
                        )
                    } else {
                        null
                    }
                    try {
                        val (prefix, eof) = TitleGenOptimizer.readBoundedPrefix(streamIn)
                        if (eof) {
                            val plain = TitleGenOptimizer.maybeGunzipBounded(prefix, ce) ?: prefix
                            val sanitized = TitleGenOptimizer.sanitizeTranslatedBufferedBody(plain, true)
                            if (sanitized != null) {
                                telCap?.observeRaw(sanitized, 0, sanitized.size)
                                writeRawResponseWithEncoding(clientOut, status, ct, null, sanitized)
                            } else {
                                if (isGzipped(ce)) {
                                    try {
                                        val decoded = gunzip(prefix)
                                        telCap?.observeRaw(decoded, 0, decoded.size)
                                    } catch (_: Throwable) {
                                    }
                                } else {
                                    telCap?.observeRaw(prefix, 0, prefix.size)
                                }
                                writeRawResponseWithEncoding(clientOut, status, ct, ce, prefix)
                            }
                            return
                        }
                        val fullStream = java.io.SequenceInputStream(java.io.ByteArrayInputStream(prefix), streamIn)
                        writeChunkedStreamResponse(status, ct, ce, fullStream, clientOut, streamMetrics, telCap)
                        return
                    } finally {
                        telCap?.finish(
                            app,
                            AiTelemetryStore.Record(
                                modelId = reqModel.ifBlank { "unknown" },
                                modelLabel = reqModel,
                                provider = "google",
                                accountId = "google:${active?.id ?: "active"}",
                                accountLabel = active?.email?.ifBlank { null } ?: "Google Account",
                                pool = "google",
                                status = status,
                                dnsAuthMs = dnsAuthMs,
                            ),
                        )
                    }
                }
                val respBytes = readAllBytes(streamIn)
                if (!isLoadCodeAssist) {
                    val sanitized = TitleGenOptimizer.sanitizeResponseBytes(respBytes, ce, false)
                    if (sanitized != null) {
                        if (trackTelemetry && status < 400 && sanitized.isNotEmpty()) {
                            val telCap = AiTelemetryStore.CaptureOutputStream(
                                clientOut,
                                isStream = false,
                                startMsOverride = dnsStartMs,
                            )
                            try {
                                telCap.observeRaw(sanitized, 0, sanitized.size)
                            } finally {
                                telCap.finish(
                                    app,
                                    AiTelemetryStore.Record(
                                        modelId = reqModel.ifBlank { "unknown" },
                                        modelLabel = reqModel,
                                        provider = "google",
                                        accountId = "google:${active?.id ?: "active"}",
                                        accountLabel = active?.email?.ifBlank { null } ?: "Google Account",
                                        pool = "google",
                                        status = status,
                                        dnsAuthMs = dnsAuthMs,
                                    ),
                                )
                            }
                        }
                        writeRawResponse(clientOut, status, ct, sanitized)
                        return
                    }
                }
                if (shouldCacheLoadCodeAssistProject(strictOAuthPassthrough, isLoadCodeAssist, active != null) &&
                    active != null
                ) {
                    try {
                        val plain = if (isGzipped(ce)) gunzip(respBytes) else respBytes
                        val lca = JSONObject(String(plain, StandardCharsets.UTF_8))
                        val proj = extractProjectIdFromLoadCodeAssist(lca)
                        if (proj.isNotEmpty()) {
                            val ca = ACCOUNT_CACHE[active.id]
                                ?: CachedAccountAuth().let { ACCOUNT_CACHE.putIfAbsent(active.id, it) ?: it }
                            ca.projectId = proj
                            ca.projectFetchedAtMs = System.currentTimeMillis()
                        }
                    } catch (_: Exception) {
                    }
                }
                if (trackTelemetry) {
                    val telCap = AiTelemetryStore.CaptureOutputStream(
                        clientOut,
                        isStream = false,
                        startMsOverride = dnsStartMs,
                    )
                    try {
                        if (status < 400 && respBytes.isNotEmpty()) {
                            val plainBody = try {
                                if (isGzipped(ce)) gunzip(respBytes) else respBytes
                            } catch (_: Exception) {
                                respBytes
                            }
                            if (plainBody.isNotEmpty()) {
                                telCap.observeRaw(plainBody, 0, plainBody.size)
                            }
                        }
                        writeRawResponseWithEncoding(clientOut, status, ct, ce, respBytes)
                    } finally {
                        telCap.finish(
                            app,
                            AiTelemetryStore.Record(
                                modelId = reqModel.ifBlank { "unknown" },
                                modelLabel = reqModel,
                                provider = "google",
                                accountId = "google:${active?.id ?: "active"}",
                                accountLabel = active?.email?.ifBlank { null } ?: "Google Account",
                                pool = "google",
                                status = status,
                                dnsAuthMs = dnsAuthMs,
                            ),
                        )
                    }
                } else {
                    writeRawResponseWithEncoding(clientOut, status, ct, ce, respBytes)
                }
                return
            }
            if (isStream && !isLoadCodeAssist) {
                if (trackTelemetry) {
                    val telCap = AiTelemetryStore.CaptureOutputStream(
                        clientOut,
                        isStream = true,
                        startMsOverride = dnsStartMs,
                    )
                    var streamErr: Throwable? = null
                    try {
                        writeChunkedStreamResponse(status, ct, ce, streamIn, clientOut, streamMetrics, telCap)
                    } catch (t: Throwable) {
                        streamErr = t
                        throw t
                    } finally {
                        val errMsg = streamErr?.let { it.message?.ifBlank { it.javaClass.simpleName } ?: it.javaClass.simpleName } ?: ""
                        val recStatus = if (streamErr != null && status < 400) 502 else status
                        telCap.finish(
                            app,
                            AiTelemetryStore.Record(
                                modelId = reqModel.ifBlank { "unknown" },
                                modelLabel = reqModel,
                                provider = "google",
                                accountId = "google:${active?.id ?: "active"}",
                                accountLabel = active?.email?.ifBlank { null } ?: "Google Account",
                                pool = "google",
                                status = recStatus,
                                dnsAuthMs = dnsAuthMs,
                                errorSnippet = if (streamErr != null) errMsg.ifEmpty { "stream aborted before completion" } else "",
                            ),
                        )
                    }
                } else {
                    writeChunkedStreamResponse(status, ct, ce, streamIn, clientOut, streamMetrics)
                }
                return
            }

            val respBytes = readAllBytes(streamIn)
            if (shouldCacheLoadCodeAssistProject(strictOAuthPassthrough, isLoadCodeAssist, active != null) &&
                active != null
            ) {
                try {
                    val plain = if (isGzipped(ce)) gunzip(respBytes) else respBytes
                    val lca = JSONObject(String(plain, StandardCharsets.UTF_8))
                    val proj = extractProjectIdFromLoadCodeAssist(lca)
                    if (proj.isNotEmpty()) {
                        val ca = ACCOUNT_CACHE[active.id]
                            ?: CachedAccountAuth().let { ACCOUNT_CACHE.putIfAbsent(active.id, it) ?: it }
                        ca.projectId = proj
                        ca.projectFetchedAtMs = System.currentTimeMillis()
                    }
                } catch (_: Exception) {
                }
            }
            if (trackTelemetry) {
                val telCap = AiTelemetryStore.CaptureOutputStream(
                    clientOut,
                    isStream = false,
                    startMsOverride = dnsStartMs,
                )
                try {
                    if (status < 400 && respBytes.isNotEmpty()) {
                        val plainBody = try {
                            if (isGzipped(ce)) gunzip(respBytes) else respBytes
                        } catch (_: Exception) {
                            respBytes
                        }
                        if (plainBody.isNotEmpty()) {
                            telCap.observeRaw(plainBody, 0, plainBody.size)
                        }
                    }
                    writeRawResponseWithEncoding(clientOut, status, ct, ce, respBytes)
                } finally {
                    val plainErr = if (status >= 400) {
                        try {
                            val b = if (isGzipped(ce)) gunzip(respBytes) else respBytes
                            String(b, StandardCharsets.UTF_8)
                        } catch (_: Exception) {
                            ""
                        }
                    } else {
                        ""
                    }
                    telCap.finish(
                        app,
                        AiTelemetryStore.Record(
                            modelId = reqModel.ifBlank { "unknown" },
                            modelLabel = reqModel,
                            provider = "google",
                            accountId = "google:${active?.id ?: "active"}",
                            accountLabel = active?.email?.ifBlank { null } ?: "Google Account",
                            pool = "google",
                            status = status,
                            dnsAuthMs = dnsAuthMs,
                            errorSnippet = plainErr,
                        ),
                    )
                }
            } else {
                writeRawResponseWithEncoding(clientOut, status, ct, ce, respBytes)
            }
        } finally {
            activeUpstream.compareAndSet(conn, null)
            conn.disconnect()
        }
    }

    @Throws(Exception::class)
    private fun executeGoogleRequestWithRetry(
        app: Context?,
        method: String,
        subPath: String,
        headers: Map<String, String>?,
        bodyStr: String,
        activeUpstream: AtomicReference<HttpURLConnection?>,
        clientCancelled: AtomicBoolean,
        strictOAuthPassthrough: Boolean
    ): UpstreamResponse {
        val up = openGoogleUpstream(
            app, method, subPath, headers, bodyStr, activeUpstream, clientCancelled, strictOAuthPassthrough
        )
        val conn = up.conn
        if (conn == null) {
            val inner = JSONObject().apply {
                put("message", up.errorMessage)
                put("code", up.status)
            }
            val err = JSONObject().put("error", inner)
            return UpstreamResponse(
                up.status,
                "application/json; charset=utf-8",
                null,
                err.toString().toByteArray(StandardCharsets.UTF_8)
            )
        }
        val status = up.status
        return try {
            var ct = conn.contentType
            if (ct.isNullOrEmpty()) ct = "application/json; charset=utf-8"
            val ce = conn.contentEncoding
            val streamIn = if (status in 200..399) conn.inputStream else conn.errorStream
            UpstreamResponse(status, ct, ce, readAllBytes(streamIn))
        } finally {
            activeUpstream.compareAndSet(conn, null)
            conn.disconnect()
        }
    }

    @Throws(IOException::class)
    private fun openGoogleConnection(
        method: String,
        subPath: String,
        headers: Map<String, String>?,
        bodyStr: String?,
        accessToken: String?
    ): HttpURLConnection = openGoogleConnectionToHost(
        CLOUDCODE_HOSTS[0], method, subPath, headers, bodyStr, accessToken, false, false, null, null
    )

    @Throws(IOException::class)
    private fun openGoogleConnectionToHost(
        host: String,
        method: String,
        subPath: String,
        headers: Map<String, String>?,
        bodyStr: String?,
        accessToken: String?,
        strictOAuthPassthrough: Boolean = false,
        forceClose: Boolean = false,
        activeUpstream: AtomicReference<HttpURLConnection?>? = null,
        clientCancelled: AtomicBoolean? = null
    ): HttpURLConnection {
        val targetUrl = host + if (subPath.startsWith("/")) subPath else "/$subPath"
        val conn = URL(targetUrl).openConnection() as HttpURLConnection
        applyKeepAliveSslFactory(conn)
        activeUpstream?.set(conn)
        if (clientCancelled != null && clientCancelled.get()) {
            activeUpstream?.compareAndSet(conn, null)
            conn.disconnect()
            throw IOException("Client cancelled request")
        }
        if ("PATCH" == method) {
            // Android's HttpURLConnection rejects PATCH with ProtocolException; tunnel via POST + override header.
            conn.requestMethod = "POST"
            conn.setRequestProperty("X-HTTP-Method-Override", "PATCH")
        } else {
            conn.requestMethod = method
        }
        conn.connectTimeout = CONNECT_TIMEOUT_MS
        conn.readTimeout = resolveReadTimeoutMs(subPath, false)
        if (forceClose) {
            conn.setRequestProperty("Connection", "close")
        }
        var incomingAuth = ""
        var hasContentType = false
        val forceIdentityEncoding = subPath.startsWith("/v1internal:streamGenerateContent")
        if (headers != null) {
            for ((k, v) in headers) {
                val kl = k.lowercase(Locale.US)
                if ("authorization" == kl) {
                    incomingAuth = v
                    continue
                }
                if ("content-type" == kl) {
                    hasContentType = true
                }
                if ("host" == kl || "content-length" == kl || "connection" == kl ||
                    "content-encoding" == kl || "transfer-encoding" == kl ||
                    (forceIdentityEncoding && "accept-encoding" == kl)
                ) {
                    continue
                }
                conn.setRequestProperty(k, v)
            }
        }
        if (forceIdentityEncoding) {
            conn.setRequestProperty("Accept-Encoding", "identity")
        }
        val effectiveAuth = resolveEffectiveAuthorizationHeader(incomingAuth, accessToken, strictOAuthPassthrough)
        if (effectiveAuth.isNotEmpty()) {
            conn.setRequestProperty("Authorization", effectiveAuth)
        }
        if ("POST" == method || "PUT" == method || "PATCH" == method) {
            if (!hasContentType) {
                conn.setRequestProperty("Content-Type", "application/json; charset=utf-8")
            }
            conn.doOutput = true
            val bytes = bodyStr?.toByteArray(StandardCharsets.UTF_8) ?: ByteArray(0)
            conn.setFixedLengthStreamingMode(bytes.size)
            if (bytes.isNotEmpty()) {
                try {
                    conn.outputStream.use { os ->
                        os.write(bytes)
                        os.flush()
                    }
                } catch (e: IOException) {
                    activeUpstream?.compareAndSet(conn, null)
                    conn.disconnect()
                    throw e
                }
            }
        }
        return conn
    }

    // -------------------------------------------------------------------------
    // Path, Project & Account Token Utilities
    // -------------------------------------------------------------------------

    @JvmStatic
    internal fun stripProxyEpochPrefix(subPath: String?): String {
        if (subPath.isNullOrEmpty()) return "/"
        if (subPath.startsWith("/s") && subPath.length > 2) {
            var i = 2
            while (i < subPath.length && subPath[i].isDigit()) {
                i++
            }
            if (i > 2) {
                if (i == subPath.length) {
                    return "/"
                }
                if (subPath[i] == '/') {
                    return subPath.substring(i)
                }
            }
        }
        return subPath
    }

    @JvmStatic
    internal fun extractProjectIdFromLoadCodeAssist(lca: JSONObject?): String {
        if (lca == null) return ""
        val obj = lca.optJSONObject("cloudaicompanionProject")
        if (obj != null) {
            return if (obj.isNull("id")) "" else obj.optString("id", "").trim()
        }
        return if (lca.isNull("cloudaicompanionProject")) "" else lca.optString("cloudaicompanionProject", "").trim()
    }

    @JvmOverloads
    @JvmStatic
    internal fun maybeRewriteProjectInJson(
        bodyStr: String?,
        activeProjectId: String?,
        subPath: String?,
        strictOAuthPassthrough: Boolean = false
    ): String {
        if (bodyStr == null) return ""
        if (strictOAuthPassthrough || bodyStr.isEmpty() || activeProjectId.isNullOrEmpty()) {
            return bodyStr
        }
        if (subPath != null && subPath.contains("loadCodeAssist")) {
            return bodyStr
        }
        val bare = if (activeProjectId.startsWith("projects/")) {
            activeProjectId.substring("projects/".length).trim()
        } else {
            activeProjectId.trim()
        }
        if (bare.isEmpty()) return bodyStr
        try {
            val obj = JSONObject(bodyStr)
            if (obj.has("project")) {
                val cur = obj.optString("project", "")
                val replacement = if (cur.startsWith("projects/")) "projects/$bare" else bare
                if (replacement != cur) {
                    obj.put("project", replacement)
                    return obj.toString()
                }
            }
        } catch (_: Exception) {
        }
        return bodyStr
    }

    @JvmStatic
    internal fun resolveAccessTokenFailureStatus(isAuthRequired: Boolean): Int =
        if (isAuthRequired) 401 else 503

    @JvmStatic
    internal fun shouldReuseCachedTokenOnForceRefresh(
        cachedToken: String?,
        cachedExpiryMs: Long,
        nowMs: Long,
        rejectedToken: String?
    ): Boolean {
        if (cachedToken.isNullOrEmpty() || rejectedToken.isNullOrEmpty()) {
            return false
        }
        return (cachedExpiryMs - TOKEN_REFRESH_MARGIN_MS) > nowMs && cachedToken != rejectedToken
    }

    private fun resolveAccessToken(
        app: Context?,
        acct: GoogleAccountPool.AccountEntry?,
        forceRefresh: Boolean,
        rejectedToken: String? = null
    ): AccessTokenResolution {
        if (acct == null) {
            return AccessTokenResolution("", 401, "Active Google account not found; please sign in again")
        }
        var now = System.currentTimeMillis()
        var cached = ACCOUNT_CACHE[acct.id]
        if (!forceRefresh && cached != null && cached.accessToken.isNotEmpty() &&
            (cached.expiryMs - TOKEN_REFRESH_MARGIN_MS) > now
        ) {
            return AccessTokenResolution(cached.accessToken, 200, "")
        }
        synchronized(AUTH_REFRESH_LOCK) {
            now = System.currentTimeMillis()
            cached = ACCOUNT_CACHE[acct.id]
            if (!forceRefresh && cached != null && cached.accessToken.isNotEmpty() &&
                (cached.expiryMs - TOKEN_REFRESH_MARGIN_MS) > now
            ) {
                return AccessTokenResolution(cached.accessToken, 200, "")
            }
            if (forceRefresh && shouldReuseCachedTokenOnForceRefresh(
                    cached?.accessToken,
                    cached?.expiryMs ?: 0L,
                    now,
                    rejectedToken
                )
            ) {
                return AccessTokenResolution(cached!!.accessToken, 200, "")
            }
            val latestAcct = GoogleAccountManager.getAccountCopyById(app, acct.id) ?: acct
            try {
                val out = RemoteAuthClient.refreshTokenFromStoreJson(app, latestAcct.tokenJson, forceRefresh)
                if (out.accessToken.isNotEmpty()) {
                    val entry = cached
                        ?: ACCOUNT_CACHE[acct.id]
                        ?: CachedAccountAuth().let { ACCOUNT_CACHE.putIfAbsent(acct.id, it) ?: it }
                    entry.accessToken = out.accessToken
                    entry.expiryMs = out.expiryMs
                    if (out.updatedTokenJson.isNotEmpty() && out.updatedTokenJson != latestAcct.tokenJson) {
                        GoogleAccountManager.updateAccountTokenJson(app, acct.id, out.updatedTokenJson)
                    }
                    return AccessTokenResolution(out.accessToken, 200, "")
                }
                return AccessTokenResolution(
                    "",
                    resolveAccessTokenFailureStatus(false),
                    "Google OAuth refresh returned empty access token"
                )
            } catch (e: RemoteAuthClient.AuthRequiredException) {
                logWarn("resolveAccessToken auth revoked for ${acct.id}: ${e.message}")
                return AccessTokenResolution(
                    "",
                    resolveAccessTokenFailureStatus(true),
                    e.message ?: "Active Google account OAuth token expired; please sign in again"
                )
            } catch (e: Exception) {
                logWarn("resolveAccessToken transient failure for ${acct.id}: ${e.message}")
                return AccessTokenResolution(
                    "",
                    resolveAccessTokenFailureStatus(false),
                    "Temporary error refreshing Google OAuth token: ${e.message ?: e.javaClass.simpleName}"
                )
            }
        }
    }

    private fun getCachedProjectId(accountId: String): String {
        val ca = ACCOUNT_CACHE[accountId]
        if (ca != null && ca.projectId.isNotEmpty() &&
            (System.currentTimeMillis() - ca.projectFetchedAtMs) < PROJECT_CACHE_TTL_MS
        ) {
            return ca.projectId
        }
        return ""
    }

    private fun resolveProjectId(app: Context?, accountId: String, accessToken: String): String {
        var cached = getCachedProjectId(accountId)
        if (cached.isNotEmpty()) return cached
        synchronized(AUTH_REFRESH_LOCK) {
            cached = getCachedProjectId(accountId)
            if (cached.isNotEmpty()) return cached
            // Upstream CloudCode loadCodeAssist protobuf IdeType enum (wire contract: must remain ANTIGRAVITY).
            val lcaBody =
                "{\"metadata\":{\"ideType\":\"ANTIGRAVITY\",\"platform\":\"PLATFORM_UNSPECIFIED\",\"pluginType\":\"GEMINI\"}}"
            var conn: HttpURLConnection? = null
            try {
                conn = openGoogleConnection("POST", "/v1internal:loadCodeAssist", null, lcaBody, accessToken)
                var code = conn.responseCode
                if ((code == 404 || code >= 500) && CLOUDCODE_HOSTS.size > 1) {
                    conn.disconnect()
                    conn = openGoogleConnectionToHost(
                        CLOUDCODE_HOSTS[1], "POST", "/v1internal:loadCodeAssist", null, lcaBody, accessToken
                    )
                    code = conn.responseCode
                }
                if (code in 200..299) {
                    val bytes = readAllBytes(conn.inputStream)
                    val ce = conn.contentEncoding
                    val plain = if (isGzipped(ce)) gunzip(bytes) else bytes
                    val lca = JSONObject(String(plain, StandardCharsets.UTF_8))
                    val proj = extractProjectIdFromLoadCodeAssist(lca)
                    if (proj.isNotEmpty()) {
                        val ca = ACCOUNT_CACHE[accountId]
                            ?: CachedAccountAuth().let { ACCOUNT_CACHE.putIfAbsent(accountId, it) ?: it }
                        ca.projectId = proj
                        ca.projectFetchedAtMs = System.currentTimeMillis()
                        return proj
                    }
                } else {
                    logWarn("resolveProjectId HTTP $code for account $accountId")
                }
            } catch (e: Exception) {
                logWarn("resolveProjectId failed for account $accountId: ${e.message}")
            } finally {
                conn?.disconnect()
            }
            return ""
        }
    }

    // -------------------------------------------------------------------------
    // Gzip / Bounded Stream Reading & HTTP Error Writers
    // -------------------------------------------------------------------------

    @Throws(IOException::class)
    private fun maybeGunzip(raw: ByteArray?, headers: Map<String, String>?): ByteArray? {
        if (raw == null || raw.isEmpty() || headers == null) return raw
        var ce: String? = null
        for ((k, v) in headers) {
            if ("content-encoding".equals(k, ignoreCase = true)) {
                ce = v
                break
            }
        }
        return if (isGzipped(ce)) gunzip(raw) else raw
    }

    private fun isGzipped(contentEncoding: String?): Boolean =
        contentEncoding != null && contentEncoding.lowercase(Locale.US).contains("gzip")

    @JvmOverloads
    @JvmStatic
    @Throws(IOException::class)
    internal fun gunzip(compressed: ByteArray?, maxBytes: Int = MAX_DECOMPRESSED_BYTES): ByteArray {
        if (compressed == null || compressed.isEmpty()) {
            return ByteArray(0)
        }
        val limit = if (maxBytes > 0) maxBytes else MAX_DECOMPRESSED_BYTES
        GZIPInputStream(ByteArrayInputStream(compressed)).use { gis ->
            val out = ByteArrayOutputStream()
            val buf = ByteArray(IO_BUF_SIZE)
            var total = 0
            while (true) {
                val n = gis.read(buf)
                if (n == -1) break
                if (n > limit - total) {
                    throw DecompressedPayloadTooLargeException(
                        "Decompressed payload exceeds maximum size ($limit bytes)"
                    )
                }
                out.write(buf, 0, n)
                total += n
            }
            return out.toByteArray()
        }
    }

    @Throws(IOException::class)
    private fun readAllBytes(input: InputStream?): ByteArray {
        if (input == null) return ByteArray(0)
        input.use { stream ->
            val out = ByteArrayOutputStream()
            val buf = ByteArray(IO_BUF_SIZE)
            var total = 0
            while (true) {
                val n = stream.read(buf)
                if (n == -1) break
                if (n > MAX_DECOMPRESSED_BYTES - total) {
                    throw IOException(
                        "Upstream response body exceeds maximum size ($MAX_DECOMPRESSED_BYTES bytes)"
                    )
                }
                out.write(buf, 0, n)
                total += n
            }
            return out.toByteArray()
        }
    }

    @Throws(IOException::class)
    private fun readUtf8(input: InputStream?): String =
        String(readAllBytes(input), StandardCharsets.UTF_8)

    @Throws(IOException::class)
    internal fun writeRawResponse(out: OutputStream, status: Int, contentType: String?, body: ByteArray?) {
        writeRawResponseWithEncoding(out, status, contentType, null, body)
    }

    @Throws(IOException::class)
    internal fun writeRawResponseWithEncoding(
        out: OutputStream,
        status: Int,
        contentType: String?,
        contentEncoding: String?,
        body: ByteArray?
    ) {
        val ct = if (contentType.isNullOrEmpty()) "application/json; charset=utf-8" else contentType
        val payload = body ?: ByteArray(0)
        val reason = when {
            status in 200..299 -> "OK"
            status == 413 -> "Payload Too Large"
            else -> "Error"
        }
        val sb = StringBuilder(160)
            .append("HTTP/1.1 ").append(status).append(' ').append(reason).append("\r\n")
            .append("Content-Type: ").append(ct).append("\r\n")
        if (!contentEncoding.isNullOrEmpty()) {
            sb.append("Content-Encoding: ").append(contentEncoding).append("\r\n")
        }
        sb.append("Content-Length: ").append(payload.size).append("\r\n")
            .append("Connection: close\r\n\r\n")
        out.write(sb.toString().toByteArray(StandardCharsets.UTF_8))
        out.write(payload)
        out.flush()
    }

    @Throws(IOException::class)
    private fun writeHttpJsonError(out: OutputStream, status: Int, message: String?) {
        val err = JSONObject()
        try {
            val inner = JSONObject().apply {
                put("message", message ?: "")
                put("code", status)
            }
            err.put("error", inner)
        } catch (_: Exception) {
        }
        writeRawResponse(
            out,
            status,
            "application/json; charset=utf-8",
            err.toString().toByteArray(StandardCharsets.UTF_8)
        )
    }

    // -------------------------------------------------------------------------
    // Pinned Loopback TLS Socket Factory (raw/agy_core_cert)
    // -------------------------------------------------------------------------

    @JvmStatic
    @Throws(Exception::class)
    internal fun createPinnedSslSocketFactory(pemStream: InputStream?): SSLSocketFactory {
        if (pemStream == null) {
            throw IllegalArgumentException("Certificate input stream is null")
        }
        val cert = CertificateFactory.getInstance("X.509").generateCertificate(pemStream)
        val pinnedCert = cert as? X509Certificate
            ?: throw CertificateException("Bundled core certificate is not an X.509 certificate")
        val expectedDigest = MessageDigest.getInstance("SHA-256").digest(pinnedCert.encoded)

        val ks = KeyStore.getInstance(KeyStore.getDefaultType())
        ks.load(null, null)
        ks.setCertificateEntry("agy_core_cert", pinnedCert)

        val tmf = TrustManagerFactory.getInstance(TrustManagerFactory.getDefaultAlgorithm())
        tmf.init(ks)
        var foundTm: X509TrustManager? = null
        for (tm in tmf.trustManagers) {
            if (tm is X509TrustManager) {
                foundTm = tm
                break
            }
        }
        val delegateTm = foundTm
            ?: throw IllegalStateException("No X509TrustManager available for pinned core certificate")

        val pinnedManagers = arrayOf<TrustManager>(
            object : X509TrustManager {
                @Throws(CertificateException::class)
                override fun checkClientTrusted(chain: Array<X509Certificate>?, authType: String?) {
                    throw CertificateException("Client authentication is not supported")
                }

                @Throws(CertificateException::class)
                override fun checkServerTrusted(chain: Array<X509Certificate>?, authType: String?) {
                    if (chain.isNullOrEmpty()) {
                        throw CertificateException("Empty server certificate chain")
                    }
                    delegateTm.checkServerTrusted(chain, authType)
                    try {
                        val actualDigest = MessageDigest.getInstance("SHA-256").digest(chain[0].encoded)
                        if (!MessageDigest.isEqual(expectedDigest, actualDigest)) {
                            throw CertificateException("Server certificate pin mismatch")
                        }
                    } catch (ce: CertificateException) {
                        throw ce
                    } catch (e: Exception) {
                        throw CertificateException("Failed to verify server certificate pin", e)
                    }
                }

                override fun getAcceptedIssuers(): Array<X509Certificate> = arrayOf(pinnedCert)
            }
        )
        val sc = SSLContext.getInstance("TLS")
        sc.init(null, pinnedManagers, SHARED_SECURE_RANDOM)
        return sc.socketFactory
    }

    @Throws(Exception::class)
    private fun getLoopbackSslFactory(context: Context?): SSLSocketFactory {
        loopbackSslFactory?.let { return it }
        if (context == null) {
            throw IllegalStateException("Context required to load bundled agy_core_cert")
        }
        synchronized(this) {
            loopbackSslFactory?.let { return it }
            val app = context.applicationContext ?: context
            val resId = app.resources.getIdentifier("agy_core_cert", "raw", app.packageName)
            if (resId == 0) {
                throw IOException("Bundled core certificate raw/agy_core_cert is missing")
            }
            app.resources.openRawResource(resId).use { certIn ->
                val factory = createPinnedSslSocketFactory(certIn)
                loopbackSslFactory = factory
                return factory
            }
        }
    }
}

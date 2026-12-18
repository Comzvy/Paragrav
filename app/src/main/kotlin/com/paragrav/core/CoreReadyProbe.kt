package com.paragrav.core

import android.content.Context
import com.paragrav.util.CoreUrl
import com.paragrav.util.ProcessUtils
import java.net.HttpURLConnection
import java.net.InetAddress
import java.net.InetSocketAddress
import java.net.Proxy
import java.net.Socket
import java.net.URL
import java.nio.charset.StandardCharsets

/** One-shot loopback HTTP readiness and per-boot CSRF identity probe of the embedded core origin. */
object CoreReadyProbe {

    const val READY_TIMEOUT_MS = 60000L

    /** Adaptive re-probe gap while the core boots: fast during initial boot, relaxed after 2s. */
    internal const val FAST_RETRY_SLEEP_MS = 15L
    internal const val SLOW_RETRY_SLEEP_MS = 35L
    internal const val FAST_PHASE_MS = 2000L
    private const val TCP_PRECHECK_TIMEOUT_MS = 80
    private const val HTTP_TIMEOUT_MS = 500
    private val EMPTY_JSON_BODY = "{}".toByteArray(StandardCharsets.UTF_8)

    /** Pure-JVM adaptive retry backoff helper (unit-testable). */
    @JvmStatic
    internal fun computeRetrySleepMs(elapsedMs: Long): Long =
        if (elapsedMs < FAST_PHASE_MS) FAST_RETRY_SLEEP_MS else SLOW_RETRY_SLEEP_MS

    /** Retained no-op hook (loopback HTTP uses per-boot CSRF identity rather than a static TLS cert). */
    @JvmStatic
    fun prewarmExpectedCert(context: Context?) {
        // No static TLS certificate is required for v2.42.0+ loopback HTTP probing.
    }

    /** Fast loopback TCP check so refused attempts skip full HTTP setup. */
    @JvmStatic
    internal fun isLoopbackPortListening(port: Int): Boolean {
        if (port !in 1..65535) return false
        return try {
            Socket().use { sock ->
                sock.connect(InetSocketAddress(InetAddress.getByName("127.0.0.1"), port), TCP_PRECHECK_TIMEOUT_MS)
                true
            }
        } catch (_: Exception) {
            false
        }
    }

    @JvmStatic
    fun probeOnce(context: Context?, port: Int): Boolean =
        probeOnce(context, port, 0L, CoreRuntimeState.csrfToken)

    @JvmStatic
    fun probeOnce(context: Context?, port: Int, elapsedMs: Long): Boolean =
        probeOnce(context, port, elapsedMs, CoreRuntimeState.csrfToken)

    /**
     * Verifies our exact `language_server` instance is accepting ConnectRPC requests on
     * `http://127.0.0.1:<port>`. When [csrfToken] is present, sends an authenticated
     * `Heartbeat` RPC so a foreign process (even another Paragrav/Antigravity UID) cannot
     * spoof readiness; falls back to `GET /healthz` when called without a token.
     */
    @JvmStatic
    fun probeOnce(context: Context?, port: Int, elapsedMs: Long, csrfToken: String?): Boolean {
        var connection: HttpURLConnection? = null
        return try {
            if (context == null) return false
            if (!isLoopbackPortListening(port)) {
                ProcessUtils.sleep(computeRetrySleepMs(elapsedMs))
                return false
            }
            val token = csrfToken?.trim().orEmpty()
            val ready = if (token.isNotEmpty()) {
                val url = URL(
                    "${CoreUrl.baseUrl(port)}/exa.language_server_pb.LanguageServerService/Heartbeat"
                )
                connection = (url.openConnection(Proxy.NO_PROXY) as HttpURLConnection).apply {
                    connectTimeout = HTTP_TIMEOUT_MS
                    readTimeout = HTTP_TIMEOUT_MS
                    useCaches = false
                    instanceFollowRedirects = false
                    requestMethod = "POST"
                    doOutput = true
                    setRequestProperty("Content-Type", "application/json")
                    setRequestProperty("Connect-Protocol-Version", "1")
                    setRequestProperty("X-Codeium-Csrf-Token", token)
                    setFixedLengthStreamingMode(EMPTY_JSON_BODY.size)
                }
                connection.outputStream.use { os -> os.write(EMPTY_JSON_BODY) }
                val code = connection.responseCode
                closeResponseQuietly(connection, code)
                code == 200
            } else {
                val url = URL("${CoreUrl.baseUrl(port)}/healthz")
                connection = (url.openConnection(Proxy.NO_PROXY) as HttpURLConnection).apply {
                    connectTimeout = HTTP_TIMEOUT_MS
                    readTimeout = HTTP_TIMEOUT_MS
                    useCaches = false
                    instanceFollowRedirects = false
                    requestMethod = "GET"
                    connect()
                }
                val code = connection.responseCode
                closeResponseQuietly(connection, code)
                code == 200
            }
            if (!ready) {
                ProcessUtils.sleep(computeRetrySleepMs(elapsedMs))
            }
            ready
        } catch (_: Exception) {
            ProcessUtils.sleep(computeRetrySleepMs(elapsedMs))
            false
        } finally {
            connection?.disconnect()
        }
    }

    private fun closeResponseQuietly(conn: HttpURLConnection, statusCode: Int) {
        try {
            val stream = if (statusCode in 200..399) conn.inputStream else conn.errorStream
            stream?.close()
        } catch (_: Exception) {
        }
    }
}

package com.paragrav.core

import android.content.Context
import android.util.Log
import com.paragrav.util.CoreUrl
import com.paragrav.util.ProcessUtils
import java.net.InetAddress
import java.net.InetSocketAddress
import java.net.Socket
import java.net.URL
import java.security.MessageDigest
import java.security.cert.CertificateFactory
import java.security.cert.X509Certificate
import javax.net.ssl.HttpsURLConnection

/** One-shot HTTPS and certificate-pin probe of the embedded core origin. */
object CoreReadyProbe {

    private const val TAG = "CoreReadyProbe"
    const val READY_TIMEOUT_MS = 60000L

    /** Adaptive re-probe gap while the core boots: fast during initial boot, relaxed after 2s. */
    internal const val FAST_RETRY_SLEEP_MS = 15L
    internal const val SLOW_RETRY_SLEEP_MS = 35L
    internal const val FAST_PHASE_MS = 2000L
    private const val TCP_PRECHECK_TIMEOUT_MS = 80
    private const val HTTPS_TIMEOUT_MS = 500

    @Volatile
    private var expectedCertDigest: ByteArray? = null

    /** Pure-JVM adaptive retry backoff helper (unit-testable). */
    @JvmStatic
    internal fun computeRetrySleepMs(elapsedMs: Long): Long =
        if (elapsedMs < FAST_PHASE_MS) FAST_RETRY_SLEEP_MS else SLOW_RETRY_SLEEP_MS

    /** Pre-computes and caches the bundled core X.509 SHA-256 digest ahead of first TLS probe. */
    @JvmStatic
    fun prewarmExpectedCert(context: Context?) {
        if (context == null || expectedCertDigest != null) return
        try {
            expectedCertDigest(context)
        } catch (_: Throwable) {
        }
    }

    /** Fast loopback TCP check so refused attempts skip full TLS/HttpsURLConnection setup. */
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
    fun probeOnce(context: Context?, port: Int): Boolean = probeOnce(context, port, 0L)

    @JvmStatic
    fun probeOnce(context: Context?, port: Int, elapsedMs: Long): Boolean {
        var connection: HttpsURLConnection? = null
        return try {
            if (context == null) return false
            if (!isLoopbackPortListening(port)) {
                ProcessUtils.sleep(computeRetrySleepMs(elapsedMs))
                return false
            }
            val url = URL(CoreUrl.startUrl(port))
            connection = (url.openConnection() as HttpsURLConnection).apply {
                connectTimeout = HTTPS_TIMEOUT_MS
                readTimeout = HTTPS_TIMEOUT_MS
                useCaches = false
                instanceFollowRedirects = false
                requestMethod = "GET"
                connect()
            }
            val responseCode = connection.responseCode
            if (responseCode < 100 || responseCode > 599) {
                return false
            }
            val chain = connection.serverCertificates
            if (chain.isEmpty() || chain[0] !is X509Certificate) {
                return false
            }
            val expected = expectedCertDigest(context)
            val actual = sha256(chain[0].encoded)
            expected != null && MessageDigest.isEqual(expected, actual)
        } catch (_: Exception) {
            ProcessUtils.sleep(computeRetrySleepMs(elapsedMs))
            false
        } finally {
            connection?.disconnect()
        }
    }

    @Throws(Exception::class)
    private fun expectedCertDigest(context: Context): ByteArray? {
        expectedCertDigest?.let { return it }
        synchronized(this) {
            expectedCertDigest?.let { return it }
            val resourceId = context.resources.getIdentifier(
                "agy_core_cert", "raw", context.packageName
            )
            if (resourceId == 0) {
                Log.e(TAG, "bundled core certificate resource is missing")
                return null
            }
            context.resources.openRawResource(resourceId).use { input ->
                val certificate = CertificateFactory.getInstance("X.509")
                    .generateCertificate(input)
                if (certificate !is X509Certificate) {
                    return null
                }
                val digest = sha256(certificate.encoded)
                expectedCertDigest = digest
                return digest
            }
        }
    }

    @Throws(Exception::class)
    private fun sha256(input: ByteArray): ByteArray =
        MessageDigest.getInstance("SHA-256").digest(input)
}

package com.paragrav.core

import android.content.Context
import android.util.Log
import com.paragrav.util.CoreUrl
import com.paragrav.util.ProcessUtils
import java.net.URL
import java.security.MessageDigest
import java.security.cert.CertificateFactory
import java.security.cert.X509Certificate
import javax.net.ssl.HttpsURLConnection

/** One-shot HTTPS and certificate-pin probe of the embedded core origin. */
object CoreReadyProbe {

    private const val TAG = "CoreReadyProbe"
    const val READY_TIMEOUT_MS = 60000L

    /** Re-probe gap while the core boots. */
    private const val RETRY_SLEEP_MS = 60L

    @Volatile
    private var expectedCertDigest: ByteArray? = null

    @JvmStatic
    fun probeOnce(context: Context?, port: Int): Boolean {
        var connection: HttpsURLConnection? = null
        return try {
            if (context == null) return false
            val url = URL(CoreUrl.startUrl(port))
            connection = (url.openConnection() as HttpsURLConnection).apply {
                connectTimeout = 800
                readTimeout = 800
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
            ProcessUtils.sleep(RETRY_SLEEP_MS)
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

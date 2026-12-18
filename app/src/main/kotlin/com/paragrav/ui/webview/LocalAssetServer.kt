package com.paragrav.ui.webview

import android.content.Context
import android.net.Uri
import android.util.Log
import android.webkit.WebResourceResponse
import com.paragrav.BuildConfig
import com.paragrav.core.CoreReadyProbe
import com.paragrav.core.CoreRuntimeState
import com.paragrav.util.CoreUrl
import com.paragrav.util.MimeTypes
import com.paragrav.util.TrustedCoreOrigin
import java.io.BufferedInputStream
import java.io.File
import java.io.FileInputStream
import java.io.IOException
import java.io.InputStream
import java.nio.charset.StandardCharsets
import java.security.MessageDigest
import java.util.Arrays
import java.util.HashMap
import java.util.Locale
import java.util.concurrent.atomic.AtomicBoolean

/**
 * Serves extracted web assets from `filesDir/web` for trusted loopback
 * requests via [android.webkit.WebViewClient.shouldInterceptRequest],
 * bypassing the core for static files while leaving RPC/streaming endpoints
 * untouched.
 *
 * Scope note: responses synthesized by `shouldInterceptRequest` bypass
 * Chromium's `net::HttpCache` and V8 `CachedMetadataHandler` disk
 * bytecode cache on Android WebView, so files are streamed directly from local
 * storage without touching the network stack. Versioned static assets
 * (`?v=<token>`) still carry `Cache-Control: public, max-age=31536000, immutable`
 * and matching `ETag` headers (while HTML/unversioned paths stay `no-cache, no-store`)
 * for deterministic cache busting across bundle/APK updates, and
 * `Access-Control-Allow-Origin` is pinned strictly to the trusted loopback core origin
 * rather than `*`.
 */
class LocalAssetServer {

    @Volatile
    private var cachedFilesPath: String? = null

    @Volatile
    private var cachedCanonicalWeb: String? = null

    /**
     * Streams bytes `0 .. (totalBytes - 1)` immediately so Chromium's background
     * script streamer downloads and parses `generated/main.js` in parallel with
     * `language_server` boot, gating ONLY the final byte on core readiness.
     */
    internal class CoreReadyGatedInputStream(
        private val delegate: InputStream,
        private val totalBytes: Long,
        private val awaitReady: (isCancelled: () -> Boolean) -> CoreRuntimeState.ReadyWaitOutcome,
        private val onCloseWake: () -> Unit = { CoreRuntimeState.wakeWaiters() },
        private val onPreloadFailed: () -> Unit = {},
    ) : InputStream() {

        @Volatile
        private var bytesDelivered: Long = 0L

        @Volatile
        private var gatePassed: Boolean = false

        @Volatile
        private var eofReached: Boolean = false

        @Volatile
        private var closed: Boolean = false

        private val failureNotified = AtomicBoolean(false)

        private fun notifyPreloadFailedOnce() {
            if (failureNotified.compareAndSet(false, true)) {
                try {
                    onPreloadFailed()
                } catch (_: Throwable) {
                }
            }
        }

        @Throws(IOException::class)
        private fun ensureGatePassed() {
            if (gatePassed) return
            if (closed) {
                notifyPreloadFailedOnce()
                throw IOException("gated asset stream closed")
            }
            val outcome = awaitReady { closed }
            if (outcome != CoreRuntimeState.ReadyWaitOutcome.READY) {
                notifyPreloadFailedOnce()
                throw IOException("core not ready for main.js execution ($outcome)")
            }
            gatePassed = true
        }

        @Throws(IOException::class)
        override fun read(): Int {
            val single = ByteArray(1)
            val n = read(single, 0, 1)
            return if (n == -1) -1 else (single[0].toInt() and 0xFF)
        }

        @Throws(IOException::class)
        override fun read(b: ByteArray, off: Int, len: Int): Int {
            if (len == 0) return 0
            if (closed) {
                if (!gatePassed || (!eofReached && bytesDelivered < totalBytes)) {
                    notifyPreloadFailedOnce()
                }
                throw IOException("gated asset stream closed")
            }
            try {
                if (!gatePassed) {
                    val beforeFinal = (totalBytes - 1L) - bytesDelivered
                    if (beforeFinal > 0L) {
                        val maxChunk = minOf(len.toLong(), beforeFinal).toInt()
                        val n = delegate.read(b, off, maxChunk)
                        if (n > 0) {
                            bytesDelivered += n
                            return n
                        }
                        // Unexpected early EOF: still honor core-ready gate before signaling EOF.
                        ensureGatePassed()
                        eofReached = true
                        return -1
                    }
                    ensureGatePassed()
                }
                val n = delegate.read(b, off, len)
                if (n > 0) {
                    bytesDelivered += n
                } else if (n == -1) {
                    eofReached = true
                }
                return n
            } catch (e: IOException) {
                if (!gatePassed || (!eofReached && bytesDelivered < totalBytes)) {
                    notifyPreloadFailedOnce()
                }
                throw e
            }
        }

        @Throws(IOException::class)
        override fun close() {
            closed = true
            if (!gatePassed || (!eofReached && bytesDelivered < totalBytes)) {
                notifyPreloadFailedOnce()
            }
            try {
                onCloseWake()
            } catch (_: Throwable) {
            }
            delegate.close()
        }
    }

    private fun resolveCanonicalWebPath(webDir: File): String {
        val rawPath = webDir.path
        val prevRaw = cachedFilesPath
        val prevCanon = cachedCanonicalWeb
        if (prevRaw == rawPath && prevCanon != null) {
            return prevCanon
        }
        val canon = webDir.canonicalPath
        cachedFilesPath = rawPath
        cachedCanonicalWeb = canon
        return canon
    }

    fun intercept(context: Context, uri: Uri?, method: String?, enginePort: Int): WebResourceResponse? {
        if (uri == null || !"GET".equals(method, ignoreCase = true)) {
            return null
        }
        if (!TrustedCoreOrigin.matches(uri, enginePort)) {
            return null
        }
        val path = uri.path
        if (path.isNullOrEmpty() || "/" == path) {
            return null
        }
        // Do not intercept RPC or streaming API endpoints
        if (path.startsWith("/exa.") || path.startsWith("/jetski.") ||
            path.contains("Service") || path.contains("connect-websocket")
        ) {
            return null
        }
        val relPath = if (path.startsWith("/")) path.substring(1) else path
        val webDir = File(context.filesDir, "web")
        val target = File(webDir, relPath)
        try {
            val canonicalWeb = resolveCanonicalWebPath(webDir)
            val canonicalTarget = target.canonicalPath
            if (!canonicalTarget.startsWith(canonicalWeb + File.separator) &&
                canonicalTarget != canonicalWeb
            ) {
                return null
            }
        } catch (_: Exception) {
            return null
        }
        if (target.isFile && target.canRead()) {
            val gateLaunchGen = resolveMainBundleGateLaunchGen(path)
            try {
                val mime = MimeTypes.getMimeType(target.name)
                val encoding = if (MimeTypes.isTextMime(mime)) "UTF-8" else null
                val fileLen = target.length()
                val headers = buildResponseHeaders(path, uri.query, fileLen, enginePort)
                val bufSize = if (fileLen >= LARGE_ASSET_THRESHOLD_BYTES) {
                    LARGE_ASSET_BUFFER_BYTES
                } else {
                    SMALL_ASSET_BUFFER_BYTES
                }
                val rawStream: InputStream = BufferedInputStream(FileInputStream(target), bufSize)
                val responseStream: InputStream = if (gateLaunchGen > 0) {
                    CoreReadyGatedInputStream(
                        delegate = rawStream,
                        totalBytes = fileLen,
                        awaitReady = { isCancelled ->
                            CoreRuntimeState.awaitReadyForLaunchGeneration(
                                gateLaunchGen,
                                CoreReadyProbe.READY_TIMEOUT_MS,
                                isCancelled,
                            )
                        },
                        onPreloadFailed = { CoreRuntimeState.markPreloadFailed(gateLaunchGen) },
                    )
                } else {
                    rawStream
                }
                return WebResourceResponse(mime, encoding, 200, "OK", headers, responseStream)
            } catch (e: Exception) {
                if (gateLaunchGen > 0) {
                    CoreRuntimeState.markPreloadFailed(gateLaunchGen)
                }
                Log.w(TAG, "intercept failed for $path", e)
            }
        }
        return null
    }

    companion object {
        private const val TAG = "WebViewHost"
        private const val SMALL_ASSET_BUFFER_BYTES = 64 * 1024
        private const val LARGE_ASSET_BUFFER_BYTES = 256 * 1024
        private const val LARGE_ASSET_THRESHOLD_BYTES = 256L * 1024L

        const val CACHE_CONTROL_IMMUTABLE = "public, max-age=31536000, immutable"
        const val CACHE_CONTROL_NO_STORE = "no-cache, no-store, must-revalidate"
        const val VERSION_QUERY_PARAM = "v"

        @Volatile
        private var cachedApkLastUpdateTime: Long = -1L

        @JvmStatic
        internal fun resolveMainBundleGateLaunchGen(path: String?): Int {
            if ("/generated/main.js" != path) return 0
            if (CoreRuntimeState.serverUrl != null || CoreRuntimeState.restarting) return 0
            val activeGen = CoreRuntimeState.activeLaunchGeneration
            return if (activeGen > 0) activeGen else 0
        }

        @JvmStatic
        internal fun shouldGateMainBundleForCoreReady(path: String?): Boolean =
            resolveMainBundleGateLaunchGen(path) > 0

        @JvmStatic
        internal fun resolveCachedApkLastUpdateTime(context: Context?): Long {
            val existing = cachedApkLastUpdateTime
            if (existing >= 0L) {
                return existing
            }
            if (context == null) {
                return 0L
            }
            return try {
                @Suppress("DEPRECATION")
                val pi = context.packageManager.getPackageInfo(context.packageName, 0)
                val ts = pi?.lastUpdateTime ?: 0L
                cachedApkLastUpdateTime = ts
                ts
            } catch (_: Throwable) {
                0L
            }
        }

        private val FINGERPRINT_FILES = arrayOf(
            ".web_installed",
            "index.html",
            "jetbox.css",
            "compiled_tailwind.css",
            "prism_bundle.js",
            "generated/main.js",
            "generated/bridge.core.js",
        )

        private val FINGERPRINT_DIRS = arrayOf(
            "generated",
            "generated/boot",
            "generated/patches",
            "i18n",
        )

        /**
         * Resolves the exact loopback `Access-Control-Allow-Origin` header value
         * for `enginePort`, or `null` when the port is unset/invalid.
         */
        @JvmStatic
        internal fun resolveAllowedOrigin(enginePort: Int): String? =
            if (enginePort in 1..65535) CoreUrl.baseUrl(enginePort) else null

        /** Builds HTTP response headers for an intercepted local web asset. */
        @JvmStatic
        internal fun buildResponseHeaders(
            path: String?,
            query: String?,
            contentLength: Long,
            enginePort: Int,
        ): MutableMap<String, String> {
            val headers = HashMap<String, String>()
            val allowedOrigin = resolveAllowedOrigin(enginePort)
            if (allowedOrigin != null) {
                headers["Access-Control-Allow-Origin"] = allowedOrigin
                headers["Vary"] = "Origin"
            }
            val cacheControl = resolveCacheControl(path, query)
            headers["Cache-Control"] = cacheControl
            if (CACHE_CONTROL_IMMUTABLE == cacheControl) {
                val ver = extractVersionToken(query)
                if (ver != null) {
                    headers["ETag"] = "\"$ver\""
                }
            }
            headers["Content-Length"] = contentLength.toString()
            return headers
        }

        /**
         * Computes a deterministic, URL-safe asset version token from the APK
         * version code, APK install/update timestamp, and extracted `files/web`
         * bundle metadata (sizes + mtimes) so any rebuilt web bundle immediately
         * invalidates cached asset URLs.
         */
        @JvmStatic
        fun computeAssetVersion(context: Context?): String {
            var webDir: File? = null
            var apkLastUpdateTime = 0L
            if (context != null) {
                try {
                    val filesDir = context.filesDir
                    if (filesDir != null) {
                        webDir = File(filesDir, "web")
                    }
                } catch (_: Throwable) {
                }
                apkLastUpdateTime = resolveCachedApkLastUpdateTime(context)
            }
            return computeAssetVersion(webDir, BuildConfig.APP_VERSION_CODE, apkLastUpdateTime)
        }

        /** Pure-JVM deterministic asset version computation (unit-testable without Android runtime). */
        @JvmStatic
        internal fun computeAssetVersion(
            webDir: File?,
            appVersionCode: Int,
            apkLastUpdateTime: Long,
        ): String {
            val fingerprint = StringBuilder(256)
            fingerprint.append("vc=").append(appVersionCode)
                .append(";apk=").append(apkLastUpdateTime)
            if (webDir != null && webDir.isDirectory) {
                for (rel in FINGERPRINT_FILES) {
                    appendFileStat(fingerprint, rel, File(webDir, rel))
                }
                for (relDir in FINGERPRINT_DIRS) {
                    val dir = File(webDir, relDir)
                    if (!dir.isDirectory) {
                        continue
                    }
                    val names = dir.list()
                    if (names == null || names.isEmpty()) {
                        continue
                    }
                    Arrays.sort(names)
                    for (name in names) {
                        if (name == null) {
                            continue
                        }
                        val lower = name.lowercase(Locale.US)
                        if (!lower.endsWith(".js") && !lower.endsWith(".mjs") && !lower.endsWith(".css")) {
                            continue
                        }
                        val f = File(dir, name)
                        if (f.isFile) {
                            appendFileStat(fingerprint, "$relDir/$name", f)
                        }
                    }
                }
            }
            val digest = shortSha256Hex(fingerprint.toString())
            return "$appVersionCode-$digest"
        }

        private fun appendFileStat(sb: StringBuilder, label: String, f: File?) {
            if (f != null && f.isFile) {
                sb.append('|').append(label)
                    .append(':').append(f.length())
                    .append(':').append(f.lastModified())
            }
        }

        private fun shortSha256Hex(input: String): String = try {
            val md = MessageDigest.getInstance("SHA-256")
            val bytes = md.digest(input.toByteArray(StandardCharsets.UTF_8))
            val hex = StringBuilder(12)
            var i = 0
            while (i < 6 && i < bytes.size) {
                hex.append(String.format(Locale.US, "%02x", bytes[i].toInt() and 0xFF))
                i++
            }
            hex.toString()
        } catch (_: Exception) {
            Integer.toHexString(input.hashCode())
        }

        /**
         * Resolves the `Cache-Control` header value for a local asset path and query string.
         */
        @JvmStatic
        internal fun resolveCacheControl(path: String?, query: String?): String {
            if (path.isNullOrEmpty() || "/" == path) {
                return CACHE_CONTROL_NO_STORE
            }
            val lower = path.lowercase(Locale.US)
            if (lower.endsWith(".html") || lower.endsWith(".htm")) {
                return CACHE_CONTROL_NO_STORE
            }
            if (isCacheableStaticAsset(lower) && extractVersionToken(query) != null) {
                return CACHE_CONTROL_IMMUTABLE
            }
            return CACHE_CONTROL_NO_STORE
        }

        @JvmStatic
        internal fun isCacheableStaticAsset(path: String?): Boolean {
            if (path.isNullOrEmpty()) {
                return false
            }
            val lower = path.lowercase(Locale.US)
            return lower.endsWith(".js") ||
                lower.endsWith(".mjs") ||
                lower.endsWith(".css") ||
                lower.endsWith(".woff2") ||
                lower.endsWith(".woff") ||
                lower.endsWith(".ttf") ||
                lower.endsWith(".svg") ||
                lower.endsWith(".png") ||
                lower.endsWith(".jpg") ||
                lower.endsWith(".jpeg") ||
                lower.endsWith(".webp") ||
                lower.endsWith(".gif") ||
                lower.endsWith(".ico")
        }

        /** Extracts and validates a safe `v=<token>` query parameter, or `null`. */
        @JvmStatic
        internal fun extractVersionToken(query: String?): String? {
            if (query.isNullOrEmpty()) {
                return null
            }
            val parts = query.split("&")
            for (part in parts) {
                val eq = part.indexOf('=')
                if (eq <= 0) {
                    continue
                }
                val key = part.substring(0, eq)
                if (VERSION_QUERY_PARAM == key) {
                    return sanitizeVersionToken(part.substring(eq + 1))
                }
            }
            return null
        }

        /** Accepts only non-empty URL- and ETag-safe tokens matching `[A-Za-z0-9._-]`. */
        @JvmStatic
        internal fun sanitizeVersionToken(raw: String?): String? {
            if (raw == null) {
                return null
            }
            val trimmed = raw.trim()
            if (trimmed.isEmpty() || trimmed.length > 64) {
                return null
            }
            for (i in 0 until trimmed.length) {
                val c = trimmed[i]
                val ok = (c in 'a'..'z') ||
                    (c in 'A'..'Z') ||
                    (c in '0'..'9') ||
                    c == '.' || c == '_' || c == '-'
                if (!ok) {
                    return null
                }
            }
            return trimmed
        }
    }
}

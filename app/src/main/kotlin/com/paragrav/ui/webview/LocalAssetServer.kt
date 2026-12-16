package com.paragrav.ui.webview

import android.content.Context
import android.net.Uri
import android.util.Log
import android.webkit.WebResourceResponse
import com.paragrav.BuildConfig
import com.paragrav.util.MimeTypes
import com.paragrav.util.TrustedCoreOrigin
import java.io.BufferedInputStream
import java.io.File
import java.io.FileInputStream
import java.io.InputStream
import java.nio.charset.StandardCharsets
import java.security.MessageDigest
import java.util.Arrays
import java.util.HashMap
import java.util.Locale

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
            val canonicalWeb = webDir.canonicalPath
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
            try {
                val mime = MimeTypes.getMimeType(target.name)
                val encoding = if (MimeTypes.isTextMime(mime)) "UTF-8" else null
                val headers = buildResponseHeaders(path, uri.query, target.length(), enginePort)
                val bis: InputStream = BufferedInputStream(FileInputStream(target), 64 * 1024)
                return WebResourceResponse(mime, encoding, 200, "OK", headers, bis)
            } catch (e: Exception) {
                Log.w(TAG, "intercept failed for $path", e)
            }
        }
        return null
    }

    companion object {
        private const val TAG = "WebViewHost"

        const val CACHE_CONTROL_IMMUTABLE = "public, max-age=31536000, immutable"
        const val CACHE_CONTROL_NO_STORE = "no-cache, no-store, must-revalidate"
        const val VERSION_QUERY_PARAM = "v"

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
            if (enginePort in 1..65535) "https://127.0.0.1:$enginePort" else null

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
                try {
                    @Suppress("DEPRECATION")
                    val pi = context.packageManager.getPackageInfo(context.packageName, 0)
                    if (pi != null) {
                        apkLastUpdateTime = pi.lastUpdateTime
                    }
                } catch (_: Throwable) {
                }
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

package com.paragrav.ui.webview

import android.util.Log
import android.webkit.WebResourceRequest
import android.webkit.WebResourceResponse
import com.paragrav.core.CoreServerService
import com.paragrav.core.WakeLockHolder
import com.paragrav.util.MimeTypes
import java.io.ByteArrayInputStream
import java.io.ByteArrayOutputStream
import java.io.FilterInputStream
import java.io.IOException
import java.io.InputStream
import java.net.HttpURLConnection
import java.net.URI
import java.net.URL
import java.net.URLEncoder
import java.nio.charset.Charset
import java.nio.charset.StandardCharsets
import java.util.LinkedHashMap
import java.util.Locale
import java.util.concurrent.ConcurrentHashMap

/**
 * Authenticates GET/HEAD subresource and API requests from the WebView to local HTTP
 * sidecar gateways (e.g., Swarm, Device Hub, Compose Preview).
 *
 * Because the main workbench loads from `http://127.0.0.1:<corePort>` while
 * sidecar gateways run on `http://localhost:<sidecarPort>`, Chromium treats the
 * iframe as cross-site and drops `SameSite=Strict` session cookies on subresources
 * (`/styles.css`, `/app.js`, `/preload.js`), causing 401 `text/plain`
 * errors under `nosniff`. Capturing the initial `?token=` and `Set-Cookie`
 * per sidecar port and forwarding them over loopback restores native rendering.
 */
class SidecarAuthProxy {

    internal class ResponseTooLargeException(
        @JvmField val limitBytes: Int,
    ) : IOException("Sidecar response exceeded $limitBytes byte limit")

    private val tokenByPort = ConcurrentHashMap<Int, String>()
    private val cookieByPort = ConcurrentHashMap<Int, String>()
    private val portLastUsed = ConcurrentHashMap<Int, Long>()

    /** Ports the UI has actually opened a sidecar on (seeded by a token-bearing navigation). */
    private val registeredSidecarPorts: MutableSet<Int> = ConcurrentHashMap.newKeySet()

    fun intercept(request: WebResourceRequest?, corePort: Int, gwPort: Int): WebResourceResponse? {
        if (request == null || request.url == null) {
            return null
        }
        val uri = request.url
        if (!"http".equals(uri.scheme, ignoreCase = true)) {
            return null
        }
        if (!isLoopbackSidecarHost(uri.host)) {
            return null
        }
        val port = uri.port
        if (!isAllowedSidecarPort(port, corePort, gwPort)) {
            return null
        }

        val method = request.method?.uppercase(Locale.US) ?: "GET"

        val reqHeaders = request.requestHeaders
        // Block cross-origin external iframes from borrowing sidecar tokens/cookies.
        if (!isTrustedSidecarCaller(reqHeaders, corePort, port)) {
            return null
        }
        var urlToken: String? = null
        try {
            urlToken = uri.getQueryParameter("token")
        } catch (_: Exception) {
        }
        if (urlToken.isNullOrBlank()) {
            urlToken = findHeaderCaseInsensitive(reqHeaders, "X-Sidecar-Token")
        }
        val hasPresentedToken = !urlToken.isNullOrBlank()
        val alreadyRegistered = registeredSidecarPorts.contains(port)

        // Allowlist: a port becomes a sidecar target only after this WebView presented a sidecar
        // token to it AND that port answered like a real sidecar gateway (session cookie). Any
        // other loopback service on the device is never proxied, even if a script in the trusted
        // origin crafts a request to it.
        if (!alreadyRegistered && !hasPresentedToken) {
            return null
        }
        portLastUsed[port] = System.nanoTime()
        if (hasPresentedToken && (!alreadyRegistered || !tokenByPort.containsKey(port))) {
            putBoundedLru(tokenByPort, port, urlToken.trim())
        }

        if ("GET" != method && "HEAD" != method) {
            return null
        }

        if (isSwipeBridgePath(uri.path)) {
            val jsBytes = if ("HEAD" == method) {
                ByteArray(0)
            } else {
                SIDECAR_SWIPE_BRIDGE_JS.toByteArray(StandardCharsets.UTF_8)
            }
            val jsHeaders = LinkedHashMap<String, String>()
            jsHeaders["Cache-Control"] = "no-store"
            jsHeaders["Content-Length"] = jsBytes.size.toString()
            return WebResourceResponse(
                "application/javascript",
                "UTF-8",
                200,
                "OK",
                jsHeaders,
                ByteArrayInputStream(jsBytes),
            )
        }

        val knownToken = tokenByPort[port]
        if (knownToken.isNullOrEmpty()) {
            return null
        }

        var conn: HttpURLConnection? = null
        try {
            var targetUrl = uri.toString()
            val cookie = cookieByPort[port]
            if (cookie.isNullOrEmpty() && urlToken.isNullOrBlank()) {
                val encodedToken = URLEncoder.encode(knownToken, "UTF-8")
                targetUrl = targetUrl + (if (targetUrl.indexOf('?') >= 0) "&token=" else "?token=") + encodedToken
            }
            conn = openSidecarConnection(
                targetUrl,
                method,
                reqHeaders,
                knownToken,
                cookie,
                uri.host ?: "127.0.0.1",
                port,
                uri.path,
            )

            val status = conn.responseCode
            val reason = sanitizeReasonPhrase(status, conn.responseMessage)

            val capturedCookie = captureSetCookies(conn, port)
            // Register only after the port answered a token-bearing request like a real sidecar:
            // it issued a session cookie, or it served a document navigation with the token
            // (the way sidecar iframes are opened). A port that rejects the token, or is not an
            // HTML sidecar UI, is never added to the allowlist.
            val tokenAcceptedDocument = status in 200..399 && isLikelyHtmlNavigation(reqHeaders, uri.path)
            if (!alreadyRegistered && hasPresentedToken && (capturedCookie || tokenAcceptedDocument)) {
                registerSidecarPort(port)
            }

            val ctParts = parseContentTypeHeader(conn.contentType, uri.path)
            val mime = ctParts[0] ?: "application/octet-stream"
            val encoding = ctParts[1]

            val respHeaders = buildSafeResponseHeaders(conn)

            if ("HEAD" != method && status in 200..399 && "text/event-stream".equals(mime, ignoreCase = true)) {
                applySseResponseTimeoutIfNeeded(conn, mime)
                val streamConn = conn
                val rawSse = streamConn.inputStream
                val sseStream: InputStream = object : FilterInputStream(rawSse) {
                    private var lastLeasePulseNanos: Long = 0L

                    private fun pulseIfActive() {
                        val now = System.nanoTime()
                        if (lastLeasePulseNanos == 0L || now - lastLeasePulseNanos >= 5_000_000_000L) {
                            lastLeasePulseNanos = now
                            CoreServerService.pulseWakeLease(
                                WakeLockHolder.LEASE_SIDECAR_SSE,
                                WakeLockHolder.TUNNEL_ACTIVITY_LEASE_TIMEOUT_MS,
                            )
                        }
                    }

                    @Throws(IOException::class)
                    override fun read(): Int {
                        val b = super.read()
                        if (b != -1) {
                            pulseIfActive()
                        }
                        return b
                    }

                    @Throws(IOException::class)
                    override fun read(b: ByteArray, off: Int, len: Int): Int {
                        val n = super.read(b, off, len)
                        if (n > 0) {
                            pulseIfActive()
                        }
                        return n
                    }

                    @Throws(IOException::class)
                    override fun close() {
                        try {
                            super.close()
                        } finally {
                            streamConn.disconnect()
                        }
                    }
                }
                conn = null
                return WebResourceResponse(mime, encoding, status, reason, respHeaders, sseStream)
            }

            var body: ByteArray
            if ("HEAD" == method || status == 204 || status == 304) {
                body = ByteArray(0)
            } else {
                if (isContentLengthOversized(conn.contentLengthLong)) {
                    Log.w(TAG, "sidecar response Content-Length exceeded cap on port $port")
                    return buildOversizedErrorResponse()
                }
                val input = if (status in 200..399) conn.inputStream else conn.errorStream
                body = try {
                    readAllBytesBounded(input, MAX_RESPONSE_BYTES)
                } catch (tooLarge: ResponseTooLargeException) {
                    Log.w(TAG, "sidecar response exceeded cap on port $port: ${tooLarge.message}")
                    return buildOversizedErrorResponse()
                }
                val ce = conn.contentEncoding
                val plainEncoding = ce.isNullOrBlank() || "identity".equals(ce.trim(), ignoreCase = true)
                if (status in 200..299 && plainEncoding && "text/html".equals(mime, ignoreCase = true)) {
                    body = injectSwipeBridgeIntoHtml(body, encoding) ?: body
                    removeHeaderIgnoreCase(respHeaders, "etag")
                    removeHeaderIgnoreCase(respHeaders, "last-modified")
                    respHeaders["Cache-Control"] = "no-store"
                }
            }

            respHeaders["Content-Length"] = body.size.toString()
            return WebResourceResponse(mime, encoding, status, reason, respHeaders, ByteArrayInputStream(body))
        } catch (e: Exception) {
            Log.w(TAG, "sidecar proxy failed for port $port: ${e.message}")
            return null
        } finally {
            conn?.disconnect()
        }
    }

    private fun registerSidecarPort(port: Int) {
        if (registeredSidecarPorts.size >= MAX_TRACKED_PORTS) {
            registeredSidecarPorts.clear()
        }
        registeredSidecarPorts.add(port)
    }

    private fun captureSetCookies(conn: HttpURLConnection, port: Int): Boolean {
        val hdrs = conn.headerFields ?: return false
        var captured = false
        var current = cookieByPort[port]
        for ((name, values) in hdrs) {
            if (name == null || !"set-cookie".equals(name, ignoreCase = true)) {
                continue
            }
            if (values == null) {
                continue
            }
            for (raw in values) {
                val nv = extractCookieNameValue(raw)
                if (nv.isNotEmpty()) {
                    current = mergeCookieHeader(current, nv)
                    captured = true
                }
            }
        }
        if (!current.isNullOrEmpty()) {
            putBoundedLru(cookieByPort, port, current)
        }
        return captured
    }

    private fun putBoundedLru(map: ConcurrentHashMap<Int, String>, port: Int, value: String) {
        if (map.size >= MAX_TRACKED_PORTS && !map.containsKey(port)) {
            val victim = map.keys.minByOrNull { portLastUsed[it] ?: 0L }
            if (victim != null) {
                map.remove(victim)
                tokenByPort.remove(victim)
                cookieByPort.remove(victim)
                registeredSidecarPorts.remove(victim)
                portLastUsed.remove(victim)
            }
        }
        portLastUsed[port] = System.nanoTime()
        map[port] = value
    }

    companion object {
        private const val TAG = "WebViewHost"
        private const val MAX_TRACKED_PORTS = 64

        internal const val CONNECT_TIMEOUT_MS = 5000
        internal const val READ_TIMEOUT_MS = 15000

        /** 5-minute streaming read timeout so idle SSE sidecar streams do not drop at 15s. */
        internal const val SSE_READ_TIMEOUT_MS = 300_000

        /** Hard 16 MiB cap for buffered non-SSE sidecar responses to prevent JVM OOM. */
        internal const val MAX_RESPONSE_BYTES = 16 * 1024 * 1024
        internal const val OVERSIZED_RESPONSE_STATUS = 502
        internal const val SWIPE_BRIDGE_PATH = "/__ag_sidecar_swipe.js"
        internal const val SWIPE_BRIDGE_SCRIPT_TAG = "<script src=\"$SWIPE_BRIDGE_PATH\"></script>"

        /**
         * Self-contained same-origin script injected into loopback sidecar HTML documents
         * (Swarm, Device Hub, Compose Preview, etc.) so horizontal rightward swipes inside
         * cross-origin plugin iframes cleanly close the enclosing right side panel without
         * interfering with inputs, sliders, or horizontally scrollable regions.
         */
        internal const val SIDECAR_SWIPE_BRIDGE_JS = "(function(){\n" +
            "  if (window.__agSidecarSwipeInstalled || window.parent === window) return;\n" +
            "  window.__agSidecarSwipeInstalled = true;\n" +
            "  var cleanup = null;\n" +
            "  var holdTimer = null;\n" +
            "  function clearHold() { if (holdTimer !== null) { clearTimeout(holdTimer); holdTimer = null; } }\n" +
            "  function reset() { clearHold(); if (cleanup) { cleanup(); cleanup = null; } }\n" +
            "  function closePanel() {\n" +
            "    var targetOrigin = window.location.origin;\n" +
            "    try {\n" +
            "      var candidate = '';\n" +
            "      if (window.location.ancestorOrigins && window.location.ancestorOrigins.length > 0) {\n" +
            "        candidate = window.location.ancestorOrigins[0];\n" +
            "      } else if (document.referrer) {\n" +
            "        candidate = new URL(document.referrer).origin;\n" +
            "      }\n" +
            "      if (candidate && /^https?:\\/\\/(127\\.0\\.0\\.1|localhost|\\[::1\\])(:\\d+)?$/i.test(candidate)) {\n" +
            "        targetOrigin = candidate;\n" +
            "      }\n" +
            "    } catch (_) {}\n" +
            "    try { window.parent.postMessage({ type: 'toggle-aux-pane', payload: { open: false } }, targetOrigin); } catch (_) {}\n" +
            "    try { window.parent.postMessage({ type: '__ag_sidecar_swipe', direction: 'right' }, targetOrigin); } catch (_) {}\n" +
            "  }\n" +
            "  window.addEventListener('touchstart', function(ev) {\n" +
            "    reset();\n" +
            "    if (!ev.touches || ev.touches.length !== 1) return;\n" +
            "    var touch = ev.touches[0];\n" +
            "    var target = touch.target || ev.target;\n" +
            "    if (!(target instanceof Element)) target = target && target.parentElement;\n" +
            "    if (!(target instanceof Element)) return;\n" +
            "    var vw = window.innerWidth || (document.documentElement ? document.documentElement.clientWidth : 0);\n" +
            "    if (vw <= 0) return;\n" +
            "    if (touch.clientX < 8 || touch.clientX > vw - 24) return;\n" +
            "    if (target.closest('input, textarea, select, [contenteditable]:not([contenteditable=\"false\"]), [role=\"textbox\"], [role=\"slider\"]')) return;\n" +
            "    var id = touch.identifier;\n" +
            "    var startTime = performance.now();\n" +
            "    var startX = touch.clientX;\n" +
            "    var startY = touch.clientY;\n" +
            "    var lastX = startX;\n" +
            "    var lastDir = 0;\n" +
            "    var maxDist = 0;\n" +
            "    var locked = false;\n" +
            "    var fired = false;\n" +
            "    var samples = [{ x: startX, t: startTime }];\n" +
            "    function findTouch(list) {\n" +
            "      if (!list) return null;\n" +
            "      for (var i = 0; i < list.length; i++) {\n" +
            "        if (list[i].identifier === id) return list[i];\n" +
            "      }\n" +
            "      return null;\n" +
            "    }\n" +
            "    function record(x) {\n" +
            "      var now = performance.now();\n" +
            "      var step = x - lastX;\n" +
            "      if (step !== 0) lastDir = step > 0 ? 1 : -1;\n" +
            "      lastX = x;\n" +
            "      if (samples.length === 1 && Math.abs(x - startX) <= 22) {\n" +
            "        samples[0].t = Math.max(samples[0].t, now - 16);\n" +
            "      }\n" +
            "      samples.push({ x: x, t: now });\n" +
            "      while (samples.length > 2 && now - samples[0].t > 120) samples.shift();\n" +
            "      var d = x - startX;\n" +
            "      if (d > maxDist) maxDist = d;\n" +
            "    }\n" +
            "    function shouldTrigger() {\n" +
            "      var dist = lastX - startX;\n" +
            "      if (dist >= 64 && maxDist - dist <= 24) return true;\n" +
            "      if (lastDir !== 1) return false;\n" +
            "      var now = performance.now();\n" +
            "      while (samples.length > 1 && now - samples[0].t > 120) samples.shift();\n" +
            "      var s0 = samples[0];\n" +
            "      var dt = now - s0.t;\n" +
            "      var recent = lastX - s0.x;\n" +
            "      return dist >= 48 && recent >= 48 && dt >= 16 && (recent / dt) >= 0.5;\n" +
            "    }\n" +
            "    function trigger() { fired = true; holdTimer = null; closePanel(); }\n" +
            "    function isBlockedByScrollOrTouchAction(el) {\n" +
            "      for (var cur = el; cur && cur !== document.documentElement; cur = cur.parentElement) {\n" +
            "        var st = window.getComputedStyle(cur);\n" +
            "        if (st.touchAction && st.touchAction !== 'auto' && st.touchAction !== 'manipulation' && !/pan-(x|left|right)/.test(st.touchAction)) {\n" +
            "          return true;\n" +
            "        }\n" +
            "        if (cur instanceof HTMLElement && (st.overflowX === 'auto' || st.overflowX === 'scroll')) {\n" +
            "          var maxScroll = cur.scrollWidth - cur.clientWidth;\n" +
            "          if (maxScroll > 1) {\n" +
            "            var isRtl = st.direction === 'rtl';\n" +
            "            var minLeft = isRtl ? -maxScroll : 0;\n" +
            "            if (cur.scrollLeft > minLeft + 1) return true;\n" +
            "          }\n" +
            "        }\n" +
            "      }\n" +
            "      return false;\n" +
            "    }\n" +
            "    function onMove(e) {\n" +
            "      var pt = e.touches && e.touches.length === 1 ? findTouch(e.touches) : null;\n" +
            "      if (!pt) { reset(); return; }\n" +
            "      if (fired) { if (e.cancelable) e.preventDefault(); return; }\n" +
            "      if (!locked) {\n" +
            "        var dx = pt.clientX - startX;\n" +
            "        var dy = pt.clientY - startY;\n" +
            "        if (Math.hypot(dx, dy) < 11) {\n" +
            "          if (performance.now() - startTime > 450) reset();\n" +
            "          return;\n" +
            "        }\n" +
            "        if (performance.now() - startTime > 450 || dx <= 0 || Math.abs(dx) <= 1.5 * Math.abs(dy) || e.defaultPrevented || isBlockedByScrollOrTouchAction(target)) {\n" +
            "          reset();\n" +
            "          return;\n" +
            "        }\n" +
            "        locked = true;\n" +
            "      }\n" +
            "      if (e.cancelable) e.preventDefault();\n" +
            "      record(pt.clientX);\n" +
            "      var dist = lastX - startX;\n" +
            "      if (dist >= 64 && maxDist - dist <= 24) {\n" +
            "        if (holdTimer === null) holdTimer = setTimeout(trigger, 220);\n" +
            "      } else {\n" +
            "        clearHold();\n" +
            "      }\n" +
            "    }\n" +
            "    function onEnd(e) {\n" +
            "      if (findTouch(e.touches)) return;\n" +
            "      reset();\n" +
            "      if (!fired && locked) {\n" +
            "        var pt = findTouch(e.changedTouches);\n" +
            "        if (pt && pt.clientX - lastX > 0) record(pt.clientX);\n" +
            "        if (shouldTrigger()) closePanel();\n" +
            "      }\n" +
            "    }\n" +
            "    function onCancel(e) { if (!findTouch(e.touches)) reset(); }\n" +
            "    function onContextMenu() { if (!fired) reset(); }\n" +
            "    window.addEventListener('touchmove', onMove, { passive: false });\n" +
            "    window.addEventListener('touchend', onEnd);\n" +
            "    window.addEventListener('touchcancel', onCancel);\n" +
            "    window.addEventListener('contextmenu', onContextMenu, true);\n" +
            "    cleanup = function() {\n" +
            "      window.removeEventListener('touchmove', onMove);\n" +
            "      window.removeEventListener('touchend', onEnd);\n" +
            "      window.removeEventListener('touchcancel', onCancel);\n" +
            "      window.removeEventListener('contextmenu', onContextMenu, true);\n" +
            "    };\n" +
            "  }, { capture: true, passive: true });\n" +
            "})();\n"

        /**
         * Ports this app itself listens on (core HTTP, system gateway, remote relay, BYOK desktop
         * bridge, CDP router, ...). None of them may ever be treated as a sidecar target.
         */
        private val APP_RESERVED_PORTS = intArrayOf(
            // Legacy 451xx block (complete 45157..45172)
            45157, 45158, 45159, 45160, 45161, 45162, 45163, 45164,
            45165, 45166, 45167, 45168, 45169, 45170, 45171, 45172,
            // Paragrav 452xx block (complete 45257..45272)
            45257, 45258, 45259, 45260, 45261, 45262, 45263, 45264,
            45265, 45266, 45267, 45268, 45269, 45270, 45271, 45272,
        )

        @JvmStatic
        internal fun isTrustedSidecarCaller(
            reqHeaders: Map<String, String>?,
            corePort: Int,
            targetPort: Int,
        ): Boolean {
            if (reqHeaders == null) return true
            val origin = findHeaderCaseInsensitive(reqHeaders, "Origin")?.trim()
            val referer = findHeaderCaseInsensitive(reqHeaders, "Referer")?.trim()
            val hasTrustedReferer = !referer.isNullOrEmpty() &&
                isTrustedLoopbackOriginOrUrl(referer, corePort, targetPort)
            if (!referer.isNullOrEmpty() && !hasTrustedReferer) {
                return false
            }
            if (!origin.isNullOrEmpty()) {
                if (origin.equals("null", ignoreCase = true)) {
                    if (!hasTrustedReferer) {
                        return false
                    }
                } else if (!isTrustedLoopbackOriginOrUrl(origin, corePort, targetPort)) {
                    return false
                }
            }
            return true
        }

        private fun isTrustedLoopbackOriginOrUrl(raw: String, corePort: Int, targetPort: Int): Boolean {
            return try {
                val u = URI(raw)
                val scheme = u.scheme?.lowercase(Locale.US) ?: return false
                if (scheme != "http" && scheme != "https") return false
                val host = u.host?.lowercase(Locale.US) ?: return false
                if (host != "127.0.0.1" && host != "localhost" && host != "::1" && host != "[::1]") {
                    return false
                }
                val p = u.port
                p == corePort || p == targetPort
            } catch (_: Exception) {
                false
            }
        }

        private fun isLikelyHtmlNavigation(reqHeaders: Map<String, String>?, path: String?): Boolean {
            val accept = findHeaderCaseInsensitive(reqHeaders, "Accept")
            if (accept != null && accept.lowercase(Locale.US).contains("text/html")) {
                return true
            }
            if (path.isNullOrEmpty() || "/" == path || path.endsWith("/")) {
                return true
            }
            val lower = path.lowercase(Locale.US)
            return lower.endsWith(".html") || lower.endsWith(".htm")
        }

        private fun removeHeaderIgnoreCase(headers: MutableMap<String, String>?, target: String?) {
            if (headers == null || target == null) {
                return
            }
            val it = headers.keys.iterator()
            while (it.hasNext()) {
                val k = it.next()
                if (target.equals(k, ignoreCase = true)) {
                    it.remove()
                }
            }
        }

        private fun copySafeRequestHeaders(
            reqHeaders: Map<String, String>?,
            conn: HttpURLConnection,
            allowConditionalCache: Boolean,
        ) {
            if (reqHeaders == null) {
                return
            }
            for ((k, v) in reqHeaders) {
                val kl = k.lowercase(Locale.US)
                if (kl == "accept" || kl == "accept-language" ||
                    kl == "range" || kl == "cache-control" ||
                    kl == "pragma" || kl == "last-event-id"
                ) {
                    conn.setRequestProperty(k, v)
                } else if (allowConditionalCache && (kl == "if-none-match" || kl == "if-modified-since")) {
                    conn.setRequestProperty(k, v)
                }
            }
        }

        private fun buildSafeResponseHeaders(conn: HttpURLConnection): MutableMap<String, String> {
            val out = LinkedHashMap<String, String>()
            val hdrs = conn.headerFields ?: return out
            for ((k, vals) in hdrs) {
                if (k == null) {
                    continue
                }
                val kl = k.lowercase(Locale.US)
                if (kl == "set-cookie" || kl == "transfer-encoding" ||
                    kl == "content-encoding" || kl == "connection" ||
                    kl == "content-length"
                ) {
                    continue
                }
                if (!vals.isNullOrEmpty()) {
                    val last = vals[vals.size - 1]
                    if (last != null) {
                        out[k] = last
                    }
                }
            }
            return out
        }

        private fun findHeaderCaseInsensitive(headers: Map<String, String>?, target: String?): String? {
            if (headers == null || target == null) {
                return null
            }
            for ((k, v) in headers) {
                if (target.equals(k, ignoreCase = true)) {
                    return v
                }
            }
            return null
        }

        private fun buildOversizedErrorResponse(): WebResourceResponse {
            val msg = "Sidecar upstream response exceeded maximum size limit"
                .toByteArray(StandardCharsets.UTF_8)
            val hdrs = LinkedHashMap<String, String>()
            hdrs["Cache-Control"] = "no-store"
            hdrs["Content-Length"] = msg.size.toString()
            return WebResourceResponse(
                "text/plain",
                "UTF-8",
                OVERSIZED_RESPONSE_STATUS,
                "Bad Gateway",
                hdrs,
                ByteArrayInputStream(msg),
            )
        }

        @JvmStatic
        @Throws(IOException::class)
        internal fun openSidecarConnection(
            targetUrl: String,
            method: String,
            reqHeaders: Map<String, String>?,
            knownToken: String?,
            cookie: String?,
            host: String,
            port: Int,
            path: String?,
        ): HttpURLConnection {
            val conn = URL(targetUrl).openConnection() as HttpURLConnection
            conn.requestMethod = method
            conn.instanceFollowRedirects = false
            conn.connectTimeout = CONNECT_TIMEOUT_MS
            val isLikelySsePath = path != null && (
                path.endsWith("/events", ignoreCase = true) ||
                    path.endsWith("/stream", ignoreCase = true) ||
                    path.endsWith("/sse", ignoreCase = true)
                )
            conn.readTimeout = if (isLikelySsePath) SSE_READ_TIMEOUT_MS else resolveReadTimeoutMs(reqHeaders, null)

            val likelyHtmlNav = isLikelyHtmlNavigation(reqHeaders, path)
            copySafeRequestHeaders(reqHeaders, conn, !likelyHtmlNav)
            conn.setRequestProperty("Accept-Encoding", "identity")
            if (!knownToken.isNullOrEmpty()) {
                conn.setRequestProperty("X-Sidecar-Token", knownToken)
            }
            conn.setRequestProperty("Sec-Fetch-Site", "same-origin")
            conn.setRequestProperty("Referer", "http://$host:$port/")

            if (!cookie.isNullOrEmpty()) {
                conn.setRequestProperty("Cookie", cookie)
            }
            return conn
        }

        @JvmStatic
        internal fun applySseResponseTimeoutIfNeeded(conn: HttpURLConnection?, responseMime: String?) {
            if (conn != null && "text/event-stream".equals(responseMime, ignoreCase = true)) {
                try {
                    conn.readTimeout = SSE_READ_TIMEOUT_MS
                } catch (_: Exception) {
                }
            }
        }

        @JvmStatic
        fun isSseRequest(reqHeaders: Map<String, String>?): Boolean {
            if (reqHeaders.isNullOrEmpty()) {
                return false
            }
            val accept = findHeaderCaseInsensitive(reqHeaders, "Accept")
            if (accept != null && accept.lowercase(Locale.US).contains("text/event-stream")) {
                return true
            }
            val lastEventId = findHeaderCaseInsensitive(reqHeaders, "Last-Event-ID")
            return !lastEventId.isNullOrBlank()
        }

        @JvmStatic
        fun resolveReadTimeoutMs(reqHeaders: Map<String, String>?, responseMime: String?): Int {
            if (isSseRequest(reqHeaders) || "text/event-stream".equals(responseMime, ignoreCase = true)) {
                return SSE_READ_TIMEOUT_MS
            }
            return READ_TIMEOUT_MS
        }

        @JvmStatic
        internal fun isContentLengthOversized(contentLength: Long): Boolean =
            isContentLengthOversized(contentLength, MAX_RESPONSE_BYTES)

        @JvmStatic
        internal fun isContentLengthOversized(contentLength: Long, maxBytes: Int): Boolean =
            contentLength > maxBytes

        @JvmStatic
        @Throws(IOException::class)
        internal fun readAllBytesBounded(input: InputStream?, maxBytes: Int): ByteArray {
            if (input == null) {
                return ByteArray(0)
            }
            if (maxBytes < 0) {
                throw IllegalArgumentException("maxBytes must be >= 0")
            }
            input.use { stream ->
                ByteArrayOutputStream().use { baos ->
                    val buf = ByteArray(8192)
                    var total = 0
                    while (true) {
                        val n = stream.read(buf)
                        if (n == -1) break
                        if (n == 0) continue
                        if (n > maxBytes - total) {
                            throw ResponseTooLargeException(maxBytes)
                        }
                        baos.write(buf, 0, n)
                        total += n
                    }
                    return baos.toByteArray()
                }
            }
        }

        // ---------------------------------------------------------------------
        // Pure-JVM static helpers (covered by SidecarAuthProxyTest)
        // ---------------------------------------------------------------------

        @JvmStatic
        fun isLoopbackSidecarHost(host: String?): Boolean {
            if (host == null) {
                return false
            }
            val h = host.trim().lowercase(Locale.US)
            return "localhost" == h || "127.0.0.1" == h
        }

        @JvmStatic
        fun isAllowedSidecarPort(port: Int, corePort: Int, gwPort: Int): Boolean {
            if (port !in 1..65535 || port == corePort || port == gwPort) {
                return false
            }
            for (reserved in APP_RESERVED_PORTS) {
                if (port == reserved) {
                    return false
                }
            }
            return true
        }

        /**
         * Splits a `Content-Type` header into `[pureMime, charsetOrNull]`.
         * Guarantees pure MIME (no `; charset=...`) because Android [WebResourceResponse]
         * treats a parameterized MIME string as malformed.
         */
        @JvmStatic
        fun parseContentTypeHeader(rawContentType: String?, fallbackPath: String?): Array<String?> {
            var mime = ""
            var charset: String? = null
            if (!rawContentType.isNullOrBlank()) {
                val parts = rawContentType.split(";")
                mime = parts[0].trim().lowercase(Locale.US)
                for (i in 1 until parts.size) {
                    val param = parts[i].trim()
                    if (param.lowercase(Locale.US).startsWith("charset=")) {
                        var cs = param.substring("charset=".length).trim()
                        if (cs.startsWith("\"") && cs.endsWith("\"") && cs.length >= 2) {
                            cs = cs.substring(1, cs.length - 1).trim()
                        }
                        if (cs.isNotEmpty()) {
                            charset = cs
                        }
                    }
                }
            }
            if (mime.isEmpty() || "application/octet-stream" == mime) {
                if (!fallbackPath.isNullOrEmpty()) {
                    val guessed = MimeTypes.getMimeType(fallbackPath)
                    if ("application/octet-stream" != guessed || mime.isEmpty()) {
                        mime = guessed
                    }
                }
            }
            if (mime.isEmpty()) {
                mime = "application/octet-stream"
            }
            if (charset == null && MimeTypes.isTextMime(mime)) {
                charset = "UTF-8"
            }
            return arrayOf(mime, charset)
        }

        @JvmStatic
        fun extractCookieNameValue(setCookieHeader: String?): String {
            if (setCookieHeader == null) {
                return ""
            }
            val semi = setCookieHeader.indexOf(';')
            val pair = (if (semi >= 0) setCookieHeader.substring(0, semi) else setCookieHeader).trim()
            val eq = pair.indexOf('=')
            if (eq <= 0) {
                return ""
            }
            val name = pair.substring(0, eq).trim()
            return if (name.isEmpty()) "" else pair
        }

        @JvmStatic
        fun mergeCookieHeader(existing: String?, nameValue: String?): String {
            if (nameValue.isNullOrBlank()) {
                return existing ?: ""
            }
            val cleanNew = nameValue.trim()
            val eq = cleanNew.indexOf('=')
            if (eq <= 0) {
                return existing ?: ""
            }
            val newName = cleanNew.substring(0, eq).trim()

            val merged = LinkedHashMap<String, String>()
            if (!existing.isNullOrBlank()) {
                val parts = existing.split(";")
                for (p in parts) {
                    val trimmed = p.trim()
                    val pEq = trimmed.indexOf('=')
                    if (pEq > 0) {
                        val k = trimmed.substring(0, pEq).trim()
                        if (k.isNotEmpty()) {
                            merged[k] = trimmed
                        }
                    }
                }
            }
            merged[newName] = cleanNew

            val sb = StringBuilder()
            for (value in merged.values) {
                if (sb.isNotEmpty()) {
                    sb.append("; ")
                }
                sb.append(value)
            }
            return sb.toString()
        }

        @JvmStatic
        fun isSwipeBridgePath(path: String?): Boolean = SWIPE_BRIDGE_PATH == path

        /**
         * Injects the same-origin `/__ag_sidecar_swipe.js` script tag into a sidecar HTML
         * response before `</head>` (or `</body>` / EOF). Idempotent if already present.
         */
        @JvmStatic
        fun injectSwipeBridgeIntoHtml(htmlBytes: ByteArray?, charsetName: String?): ByteArray? {
            if (htmlBytes == null || htmlBytes.isEmpty()) {
                return htmlBytes
            }
            var cs: Charset = StandardCharsets.UTF_8
            if (!charsetName.isNullOrBlank()) {
                try {
                    cs = Charset.forName(charsetName.trim())
                } catch (_: Exception) {
                }
            }
            val html = String(htmlBytes, cs)
            if (html.contains(SWIPE_BRIDGE_PATH)) {
                return htmlBytes
            }
            val lower = html.lowercase(Locale.US)
            var pos = lower.indexOf("</head>")
            if (pos < 0) {
                pos = lower.indexOf("</body>")
            }
            val injected = if (pos >= 0) {
                html.substring(0, pos) + SWIPE_BRIDGE_SCRIPT_TAG + html.substring(pos)
            } else {
                html + SWIPE_BRIDGE_SCRIPT_TAG
            }
            return injected.toByteArray(cs)
        }

        @JvmStatic
        fun sanitizeReasonPhrase(status: Int, rawReason: String?): String {
            if (rawReason != null) {
                val trimmed = rawReason.trim()
                if (trimmed.isNotEmpty()) {
                    return trimmed
                }
            }
            if (status in 200..299) {
                return "OK"
            }
            if (status in 300..399) {
                return "Redirect"
            }
            return "Error"
        }
    }
}

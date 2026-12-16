package com.paragrav.ui.webview

import org.junit.Test
import java.io.ByteArrayInputStream
import java.io.InputStream
import java.nio.charset.StandardCharsets
import java.util.Arrays
import java.util.HashMap

/**
 * Pure-JVM + JUnit 4 unit tests for [SidecarAuthProxy] pure-JVM routing,
 * MIME/charset splitting, cookie merging, SSE timeouts, bounded reads, and swipe bridge injection.
 */
class SidecarAuthProxyTest {

    private var passed = 0

    private fun assertEq(label: String, expected: Any?, actual: Any?) {
        if (expected != actual) {
            throw AssertionError("$label: expected <$expected> but got <$actual>")
        }
        passed++
    }

    private fun assertTrue(label: String, cond: Boolean) {
        if (!cond) {
            throw AssertionError("$label: expected true")
        }
        passed++
    }

    private fun assertFalse(label: String, cond: Boolean) {
        if (cond) {
            throw AssertionError("$label: expected false")
        }
        passed++
    }

    private fun testHostAndPortGuards() {
        assertTrue("localhost", SidecarAuthProxy.isLoopbackSidecarHost("localhost"))
        assertTrue("LOCALHOST case", SidecarAuthProxy.isLoopbackSidecarHost("LOCALHOST"))
        assertTrue("127.0.0.1", SidecarAuthProxy.isLoopbackSidecarHost("127.0.0.1"))
        assertFalse("example.com", SidecarAuthProxy.isLoopbackSidecarHost("example.com"))
        assertFalse("null host", SidecarAuthProxy.isLoopbackSidecarHost(null))

        assertTrue("valid sidecar port", SidecarAuthProxy.isAllowedSidecarPort(33573, 45257, 45260))
        assertFalse("reject core port", SidecarAuthProxy.isAllowedSidecarPort(45257, 45257, 45260))
        assertFalse("reject gateway port", SidecarAuthProxy.isAllowedSidecarPort(45260, 45257, 45260))
        for (reserved in intArrayOf(
            45257, 45258, 45259, 45260, 45261, 45262, 45264, 45266, 45268, 45269, 45270, 45271, 45272,
            45157, 45158, 45159, 45160, 45161, 45162, 45164, 45166, 45168, 45169, 45170,
        )) {
            assertFalse(
                "reject reserved app port $reserved",
                SidecarAuthProxy.isAllowedSidecarPort(reserved, 39123, 39124),
            )
        }
        assertFalse("reject -1 port", SidecarAuthProxy.isAllowedSidecarPort(-1, 45257, 45260))
        assertFalse("reject 0 port", SidecarAuthProxy.isAllowedSidecarPort(0, 45257, 45260))
        assertFalse("reject >65535 port", SidecarAuthProxy.isAllowedSidecarPort(70000, 45257, 45260))
    }

    private fun testContentTypeParsing() {
        val css = SidecarAuthProxy.parseContentTypeHeader("text/css; charset=utf-8", "/styles.css")
        assertEq("css mime", "text/css", css[0])
        assertEq("css charset", "utf-8", css[1])

        val js = SidecarAuthProxy.parseContentTypeHeader("application/javascript", "/app.js")
        assertEq("js mime", "application/javascript", js[0])
        assertEq("js default charset", "UTF-8", js[1])

        val fallbackCss = SidecarAuthProxy.parseContentTypeHeader("", "/hive.css")
        assertEq("fallback css mime", "text/css", fallbackCss[0])
        assertEq("fallback css charset", "UTF-8", fallbackCss[1])

        val png = SidecarAuthProxy.parseContentTypeHeader("image/png", "/frame.png")
        assertEq("png mime", "image/png", png[0])
        assertEq("png binary charset null", null, png[1])
    }

    private fun testCookieAndReasonHelpers() {
        assertEq(
            "extract cookie nv",
            "agy_ui_session=abc123",
            SidecarAuthProxy.extractCookieNameValue("agy_ui_session=abc123; Path=/; HttpOnly; SameSite=Strict"),
        )
        assertEq("empty cookie on invalid", "", SidecarAuthProxy.extractCookieNameValue("invalid_no_eq"))

        val merged = SidecarAuthProxy.mergeCookieHeader("foo=1; agy_ui_session=old", "agy_ui_session=new")
        assertEq("merge updates existing cookie", "foo=1; agy_ui_session=new", merged)

        assertEq("sanitize empty 200", "OK", SidecarAuthProxy.sanitizeReasonPhrase(200, ""))
        assertEq("sanitize null 302", "Redirect", SidecarAuthProxy.sanitizeReasonPhrase(302, null))
        assertEq("sanitize null 401", "Error", SidecarAuthProxy.sanitizeReasonPhrase(401, null))
        assertEq(
            "preserve custom reason",
            "Unauthorized",
            SidecarAuthProxy.sanitizeReasonPhrase(401, "Unauthorized"),
        )
    }

    private fun testSwipeBridgeHtmlInjection() {
        assertTrue("swipe bridge route matches", SidecarAuthProxy.isSwipeBridgePath(SidecarAuthProxy.SWIPE_BRIDGE_PATH))
        assertFalse("normal route rejected", SidecarAuthProxy.isSwipeBridgePath("/app.js"))
        assertFalse("null route rejected", SidecarAuthProxy.isSwipeBridgePath(null))

        val sample = "<!DOCTYPE html><html><head><title>Swarm</title></head><body>ok</body></html>"
            .toByteArray(StandardCharsets.UTF_8)
        val injected = SidecarAuthProxy.injectSwipeBridgeIntoHtml(sample, "UTF-8")!!
        val out = String(injected, StandardCharsets.UTF_8)
        assertTrue(
            "script tag inserted before </head>",
            out.contains("<title>Swarm</title>${SidecarAuthProxy.SWIPE_BRIDGE_SCRIPT_TAG}</head>"),
        )

        // Idempotent: calling twice does not duplicate the script tag
        val twice = SidecarAuthProxy.injectSwipeBridgeIntoHtml(injected, "UTF-8")!!
        val outTwice = String(twice, StandardCharsets.UTF_8)
        assertEq("idempotent injection", out, outTwice)

        // Fallback when no </head> exists
        val bodyOnly = "<html><body>hello</body></html>".toByteArray(StandardCharsets.UTF_8)
        val bodyOut = String(
            SidecarAuthProxy.injectSwipeBridgeIntoHtml(bodyOnly, "UTF-8")!!,
            StandardCharsets.UTF_8,
        )
        assertTrue(
            "fallback before </body>",
            bodyOut.contains("hello${SidecarAuthProxy.SWIPE_BRIDGE_SCRIPT_TAG}</body>"),
        )

        // Verify bridge script posts both toggle-aux-pane and __ag_sidecar_swipe messages
        assertTrue(
            "bridge posts toggle-aux-pane",
            SidecarAuthProxy.SIDECAR_SWIPE_BRIDGE_JS.contains("toggle-aux-pane"),
        )
        assertTrue(
            "bridge posts __ag_sidecar_swipe",
            SidecarAuthProxy.SIDECAR_SWIPE_BRIDGE_JS.contains("__ag_sidecar_swipe"),
        )
    }

    private fun testSseTimeoutDetectionAndConnectionConfig() {
        assertTrue(
            "connect timeout stays tight (<= 15s)",
            SidecarAuthProxy.CONNECT_TIMEOUT_MS in 1..15_000,
        )
        assertTrue(
            "SSE read timeout exceeds 15s default",
            SidecarAuthProxy.SSE_READ_TIMEOUT_MS > SidecarAuthProxy.READ_TIMEOUT_MS,
        )

        val jsonHdrs = HashMap<String, String>()
        jsonHdrs["Accept"] = "application/json"
        assertFalse("application/json is not SSE", SidecarAuthProxy.isSseRequest(jsonHdrs))
        assertEq(
            "normal request gets 15s read timeout",
            SidecarAuthProxy.READ_TIMEOUT_MS,
            SidecarAuthProxy.resolveReadTimeoutMs(jsonHdrs, null),
        )

        val sseAcceptHdrs = HashMap<String, String>()
        sseAcceptHdrs["accept"] = "text/event-stream, */*;q=0.1"
        assertTrue("Accept: text/event-stream detected as SSE", SidecarAuthProxy.isSseRequest(sseAcceptHdrs))
        assertEq(
            "SSE Accept gets streaming read timeout",
            SidecarAuthProxy.SSE_READ_TIMEOUT_MS,
            SidecarAuthProxy.resolveReadTimeoutMs(sseAcceptHdrs, null),
        )

        val lastEventHdrs = HashMap<String, String>()
        lastEventHdrs["Last-Event-ID"] = "evt-42"
        assertTrue("Last-Event-ID detected as SSE", SidecarAuthProxy.isSseRequest(lastEventHdrs))
        assertEq(
            "Last-Event-ID gets streaming read timeout",
            SidecarAuthProxy.SSE_READ_TIMEOUT_MS,
            SidecarAuthProxy.resolveReadTimeoutMs(lastEventHdrs, null),
        )

        assertEq(
            "response text/event-stream upgrades timeout even without Accept header",
            SidecarAuthProxy.SSE_READ_TIMEOUT_MS,
            SidecarAuthProxy.resolveReadTimeoutMs(jsonHdrs, "text/event-stream"),
        )

        // Verify actual HttpURLConnection timeout wiring via openSidecarConnection & applySseResponseTimeoutIfNeeded
        val normalConn = SidecarAuthProxy.openSidecarConnection(
            "http://127.0.0.1:33573/api/state", "GET", jsonHdrs, "tok", null, "127.0.0.1", 33573, "/api/state",
        )
        try {
            assertEq("normal conn connect timeout", SidecarAuthProxy.CONNECT_TIMEOUT_MS, normalConn.connectTimeout)
            assertEq("normal conn read timeout", SidecarAuthProxy.READ_TIMEOUT_MS, normalConn.readTimeout)
            SidecarAuthProxy.applySseResponseTimeoutIfNeeded(normalConn, "text/event-stream")
            assertEq(
                "response-detected SSE upgrades conn read timeout",
                SidecarAuthProxy.SSE_READ_TIMEOUT_MS,
                normalConn.readTimeout,
            )
        } finally {
            normalConn.disconnect()
        }

        val sseConn = SidecarAuthProxy.openSidecarConnection(
            "http://127.0.0.1:33573/events", "GET", sseAcceptHdrs, "tok", null, "127.0.0.1", 33573, "/events",
        )
        try {
            assertEq("SSE conn keeps tight connect timeout", SidecarAuthProxy.CONNECT_TIMEOUT_MS, sseConn.connectTimeout)
            assertEq(
                "SSE conn starts with streaming read timeout",
                SidecarAuthProxy.SSE_READ_TIMEOUT_MS,
                sseConn.readTimeout,
            )
        } finally {
            sseConn.disconnect()
        }
    }

    private fun testBoundedReadAllBytesAndSizeCap() {
        assertEq("default response cap is 16 MiB", 16 * 1024 * 1024, SidecarAuthProxy.MAX_RESPONSE_BYTES)
        assertEq("oversized response status is 502", 502, SidecarAuthProxy.OVERSIZED_RESPONSE_STATUS)
        assertFalse("unknown Content-Length (-1) not oversized", SidecarAuthProxy.isContentLengthOversized(-1L))
        assertFalse(
            "exact 16 MiB Content-Length allowed",
            SidecarAuthProxy.isContentLengthOversized(SidecarAuthProxy.MAX_RESPONSE_BYTES.toLong()),
        )
        assertTrue(
            "16 MiB + 1 Content-Length rejected",
            SidecarAuthProxy.isContentLengthOversized(SidecarAuthProxy.MAX_RESPONSE_BYTES.toLong() + 1L),
        )

        assertEq("null stream yields empty bytes", 0, SidecarAuthProxy.readAllBytesBounded(null, 1024).size)

        val exact = ByteArray(1024)
        Arrays.fill(exact, 'A'.code.toByte())
        val gotExact = SidecarAuthProxy.readAllBytesBounded(ByteArrayInputStream(exact), 1024)
        assertEq("exact limit read succeeds", 1024, gotExact.size)

        val overByOne = ByteArray(1025)
        var threwOver = false
        try {
            SidecarAuthProxy.readAllBytesBounded(ByteArrayInputStream(overByOne), 1024)
        } catch (expected: SidecarAuthProxy.ResponseTooLargeException) {
            threwOver = true
            assertEq("exception records limitBytes", 1024, expected.limitBytes)
        }
        assertTrue("limit + 1 throws ResponseTooLargeException", threwOver)

        // Infinite synthetic stream must abort quickly with ResponseTooLargeException without OOM
        val readsPerformed = intArrayOf(0)
        val infiniteStream = object : InputStream() {
            override fun read(): Int {
                readsPerformed[0]++
                return 'X'.code
            }

            override fun read(b: ByteArray, off: Int, len: Int): Int {
                readsPerformed[0]++
                Arrays.fill(b, off, off + len, 'X'.code.toByte())
                return len
            }
        }
        var threwInfinite = false
        try {
            SidecarAuthProxy.readAllBytesBounded(infiniteStream, 32 * 1024)
        } catch (_: SidecarAuthProxy.ResponseTooLargeException) {
            threwInfinite = true
        }
        assertTrue("infinite stream aborted by size cap", threwInfinite)
        assertTrue("stopped reading promptly within cap", readsPerformed[0] <= 6)
    }

    @Test
    fun runSuite() {
        passed = 0
        testHostAndPortGuards()
        testContentTypeParsing()
        testCookieAndReasonHelpers()
        testSwipeBridgeHtmlInjection()
        testSseTimeoutDetectionAndConnectionConfig()
        testBoundedReadAllBytesAndSizeCap()
        println("SidecarAuthProxyTest: ALL $passed ASSERTIONS PASSED")
    }

    companion object {
        @JvmStatic
        fun main(args: Array<String>) {
            SidecarAuthProxyTest().runSuite()
        }
    }
}

package com.paragrav.ui.webview

import org.junit.Test

/**
 * Pure-JVM + JUnit 4 unit tests for [AgyWebChromeClient] WebView camera/mic permission
 * origin validation helpers.
 */
class WebPermissionOriginTest {

    private var passed = 0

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

    private fun testTrustedLoopbackOriginsAllowed() {
        assertTrue(
            "exact http 127.0.0.1:45257",
            AgyWebChromeClient.isTrustedPermissionOriginUrl("http://127.0.0.1:45257", 45257),
        )
        assertTrue(
            "exact http 127.0.0.1:45257 with slash",
            AgyWebChromeClient.isTrustedPermissionOriginUrl("http://127.0.0.1:45257/", 45257),
        )
        assertTrue(
            "case-insensitive HTTP scheme",
            AgyWebChromeClient.isTrustedPermissionOriginUrl("HTTP://127.0.0.1:45257/", 45257),
        )
        assertTrue(
            "dev port 45258 matches expected 45258",
            AgyWebChromeClient.isTrustedPermissionOriginUrl("http://127.0.0.1:45258/", 45258),
        )
        assertTrue(
            "origin parts exact match",
            AgyWebChromeClient.isTrustedOriginParts("http", "127.0.0.1", null, 45257, 45257),
        )
    }

    private fun testUntrustedOriginsDenied() {
        // Null / empty / whitespace / control chars
        assertFalse("null origin url", AgyWebChromeClient.isTrustedPermissionOriginUrl(null, 45257))
        assertFalse("null android Uri", AgyWebChromeClient.isTrustedPermissionOrigin(null, 45257))
        assertFalse("empty origin url", AgyWebChromeClient.isTrustedPermissionOriginUrl("", 45257))
        assertFalse(
            "leading space",
            AgyWebChromeClient.isTrustedPermissionOriginUrl(" http://127.0.0.1:45257/", 45257),
        )
        assertFalse(
            "trailing newline",
            AgyWebChromeClient.isTrustedPermissionOriginUrl("http://127.0.0.1:45257/\n", 45257),
        )

        // Arbitrary HTTP/HTTPS iframes and host spoofs
        assertFalse("https://evil.com", AgyWebChromeClient.isTrustedPermissionOriginUrl("https://evil.com", 45257))
        assertFalse(
            "http://evil.com:45257",
            AgyWebChromeClient.isTrustedPermissionOriginUrl("http://evil.com:45257/", 45257),
        )
        assertFalse(
            "subdomain spoof 127.0.0.1.evil.com",
            AgyWebChromeClient.isTrustedPermissionOriginUrl("http://127.0.0.1.evil.com:45257/", 45257),
        )
        assertFalse(
            "localhost instead of 127.0.0.1",
            AgyWebChromeClient.isTrustedPermissionOriginUrl("http://localhost:45257/", 45257),
        )
        assertFalse(
            "ipv6 loopback instead of 127.0.0.1",
            AgyWebChromeClient.isTrustedPermissionOriginUrl("http://[::1]:45257/", 45257),
        )

        // Wrong scheme or wrong port
        assertFalse(
            "https://127.0.0.1:9999 wrong scheme & port",
            AgyWebChromeClient.isTrustedPermissionOriginUrl("https://127.0.0.1:9999", 45257),
        )
        assertFalse(
            "https://127.0.0.1:45257 mismatched https scheme",
            AgyWebChromeClient.isTrustedPermissionOriginUrl("https://127.0.0.1:45257/", 45257),
        )
        assertFalse(
            "http://127.0.0.1:9999 wrong port",
            AgyWebChromeClient.isTrustedPermissionOriginUrl("http://127.0.0.1:9999/", 45257),
        )
        assertFalse(
            "http://127.0.0.1:45258 wrong port",
            AgyWebChromeClient.isTrustedPermissionOriginUrl("http://127.0.0.1:45258/", 45257),
        )
        assertFalse(
            "missing explicit port",
            AgyWebChromeClient.isTrustedPermissionOriginUrl("http://127.0.0.1/", 45257),
        )

        // UserInfo / authority tricks
        assertFalse(
            "userInfo present",
            AgyWebChromeClient.isTrustedPermissionOriginUrl("http://user@127.0.0.1:45257/", 45257),
        )
        assertFalse(
            "empty userInfo",
            AgyWebChromeClient.isTrustedPermissionOriginUrl("http://@127.0.0.1:45257/", 45257),
        )
        assertFalse(
            "authority spoof with @evil.com",
            AgyWebChromeClient.isTrustedPermissionOriginUrl("http://127.0.0.1:45257@evil.com/", 45257),
        )

        // Special/opaque schemes
        assertFalse("file://", AgyWebChromeClient.isTrustedPermissionOriginUrl("file://", 45257))
        assertFalse("file:///etc/passwd", AgyWebChromeClient.isTrustedPermissionOriginUrl("file:///etc/passwd", 45257))
        assertFalse(
            "file://127.0.0.1:45257/index.html",
            AgyWebChromeClient.isTrustedPermissionOriginUrl("file://127.0.0.1:45257/index.html", 45257),
        )
        assertFalse("about:blank", AgyWebChromeClient.isTrustedPermissionOriginUrl("about:blank", 45257))
        assertFalse("javascript:alert(1)", AgyWebChromeClient.isTrustedPermissionOriginUrl("javascript:alert(1)", 45257))
        assertFalse("data:text/html,hi", AgyWebChromeClient.isTrustedPermissionOriginUrl("data:text/html,hi", 45257))
        assertFalse(
            "malformed URI",
            AgyWebChromeClient.isTrustedPermissionOriginUrl("http://127.0.0.1:notaport/", 45257),
        )

        // Invalid expectedPort must fail closed
        assertFalse("expectedPort 0", AgyWebChromeClient.isTrustedPermissionOriginUrl("http://127.0.0.1:45257/", 0))
        assertFalse("expectedPort -1", AgyWebChromeClient.isTrustedPermissionOriginUrl("http://127.0.0.1/", -1))
        assertFalse(
            "expectedPort > 65535",
            AgyWebChromeClient.isTrustedPermissionOriginUrl("http://127.0.0.1:45257/", 70000),
        )
        assertFalse(
            "parts with non-null userInfo",
            AgyWebChromeClient.isTrustedOriginParts("http", "127.0.0.1", "u", 45257, 45257),
        )
        assertFalse(
            "parts with invalid expectedPort -1",
            AgyWebChromeClient.isTrustedOriginParts("http", "127.0.0.1", null, -1, -1),
        )
    }

    private fun testRemoteRelayOriginValidation() {
        // Exact remote relay HTTP loopback origins allowed for relay matcher
        assertTrue(
            "exact remote relay http 127.0.0.1:45262",
            AgyWebChromeClient.isTrustedRemoteRelayOriginUrl("http://127.0.0.1:45262", 45262),
        )
        assertTrue(
            "exact remote relay http 127.0.0.1:45262 with slash",
            AgyWebChromeClient.isTrustedRemoteRelayOriginUrl("http://127.0.0.1:45262/", 45262),
        )
        assertTrue(
            "case-insensitive HTTP scheme for relay",
            AgyWebChromeClient.isTrustedRemoteRelayOriginUrl("HTTP://127.0.0.1:45262/", 45262),
        )
        assertTrue(
            "fallback remote relay port 45264",
            AgyWebChromeClient.isTrustedRemoteRelayOriginUrl("http://127.0.0.1:45264/", 45264),
        )
        assertTrue(
            "remote relay parts exact match",
            AgyWebChromeClient.isTrustedRemoteRelayOriginParts("http", "127.0.0.1", null, 45262, 45262),
        )

        // Core validator MUST still reject remote relay port when expecting core port
        assertFalse(
            "core validator rejects http://127.0.0.1:45262/ when expecting 45257",
            AgyWebChromeClient.isTrustedPermissionOriginUrl("http://127.0.0.1:45262/", 45257),
        )
        assertFalse(
            "core validator rejects https://127.0.0.1:45262/ even with port 45262",
            AgyWebChromeClient.isTrustedPermissionOriginUrl("https://127.0.0.1:45262/", 45262),
        )

        // Remote relay validator MUST reject wrong scheme, wrong port, non-127.0.0.1, userInfo, opaque/null
        assertFalse("relay rejects null url", AgyWebChromeClient.isTrustedRemoteRelayOriginUrl(null, 45262))
        assertFalse("relay rejects null Uri", AgyWebChromeClient.isTrustedRemoteRelayOrigin(null, 45262))
        assertFalse(
            "relay rejects https scheme",
            AgyWebChromeClient.isTrustedRemoteRelayOriginUrl("https://127.0.0.1:45262/", 45262),
        )
        assertFalse(
            "relay rejects core origin",
            AgyWebChromeClient.isTrustedRemoteRelayOriginUrl("http://127.0.0.1:45257/", 45262),
        )
        assertFalse(
            "relay rejects wrong port 45264 when active is 45262",
            AgyWebChromeClient.isTrustedRemoteRelayOriginUrl("http://127.0.0.1:45264/", 45262),
        )
        assertFalse(
            "relay rejects wrong port 9999",
            AgyWebChromeClient.isTrustedRemoteRelayOriginUrl("http://127.0.0.1:9999/", 45262),
        )
        assertFalse(
            "relay rejects localhost",
            AgyWebChromeClient.isTrustedRemoteRelayOriginUrl("http://localhost:45262/", 45262),
        )
        assertFalse(
            "relay rejects evil.com",
            AgyWebChromeClient.isTrustedRemoteRelayOriginUrl("http://evil.com:45262/", 45262),
        )
        assertFalse(
            "relay rejects userInfo",
            AgyWebChromeClient.isTrustedRemoteRelayOriginUrl("http://user@127.0.0.1:45262/", 45262),
        )
        assertFalse(
            "relay rejects empty userInfo",
            AgyWebChromeClient.isTrustedRemoteRelayOriginUrl("http://@127.0.0.1:45262/", 45262),
        )
        assertFalse("relay rejects about:blank", AgyWebChromeClient.isTrustedRemoteRelayOriginUrl("about:blank", 45262))
        assertFalse(
            "relay rejects file://",
            AgyWebChromeClient.isTrustedRemoteRelayOriginUrl("file:///etc/passwd", 45262),
        )
        assertFalse(
            "relay rejects inactive port -1",
            AgyWebChromeClient.isTrustedRemoteRelayOriginUrl("http://127.0.0.1:45262/", -1),
        )
        assertFalse(
            "relay rejects port 0",
            AgyWebChromeClient.isTrustedRemoteRelayOriginUrl("http://127.0.0.1:45262/", 0),
        )

        // Combined MainActivity validator: relay origin only allowed while active
        assertTrue(
            "app allows core when relay inactive",
            AgyWebChromeClient.isTrustedAppPermissionOriginUrl("http://127.0.0.1:45257/", 45257, -1),
        )
        assertFalse(
            "app denies relay when relay inactive (-1)",
            AgyWebChromeClient.isTrustedAppPermissionOriginUrl("http://127.0.0.1:45262/", 45257, -1),
        )
        assertTrue(
            "app allows core when relay active",
            AgyWebChromeClient.isTrustedAppPermissionOriginUrl("http://127.0.0.1:45257/", 45257, 45262),
        )
        assertTrue(
            "app allows exact active relay port",
            AgyWebChromeClient.isTrustedAppPermissionOriginUrl("http://127.0.0.1:45262/", 45257, 45262),
        )
        assertFalse(
            "app denies different relay port when relay active",
            AgyWebChromeClient.isTrustedAppPermissionOriginUrl("http://127.0.0.1:45264/", 45257, 45262),
        )
        assertFalse(
            "app denies evil.com even when relay active",
            AgyWebChromeClient.isTrustedAppPermissionOriginUrl("https://evil.com/", 45257, 45262),
        )
        assertFalse(
            "app denies null Uri",
            AgyWebChromeClient.isTrustedAppPermissionOrigin(null, 45257, 45262),
        )
    }

    @Test
    fun runSuite() {
        passed = 0
        testTrustedLoopbackOriginsAllowed()
        testUntrustedOriginsDenied()
        testRemoteRelayOriginValidation()
        println("WebPermissionOriginTest: ALL $passed ASSERTIONS PASSED")
    }

    companion object {
        @JvmStatic
        fun main(args: Array<String>) {
            WebPermissionOriginTest().runSuite()
        }
    }
}

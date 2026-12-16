package com.paragrav.ui.webview

import com.paragrav.ui.webview.PopupWindowHandler.PopupUrlAction
import org.junit.Test

/**
 * Pure-JVM + JUnit 4 unit tests for [PopupWindowHandler] URL classification and
 * unsafe scheme / credential / control-character blocking.
 */
class PopupWindowHandlerTest {

    private var passed = 0

    private fun assertEq(label: String, expected: Any?, actual: Any?) {
        if (expected != actual) {
            throw AssertionError("$label: expected <$expected> but got <$actual>")
        }
        passed++
    }

    private fun testAllowedBlankAndExternalUrls() {
        assertEq(
            "about:blank allowed",
            PopupUrlAction.ALLOW_BLANK,
            PopupWindowHandler.classifyPopupUrl("about:blank"),
        )
        assertEq(
            "ABOUT:BLANK case-insensitive",
            PopupUrlAction.ALLOW_BLANK,
            PopupWindowHandler.classifyPopupUrl("ABOUT:BLANK"),
        )
        assertEq(
            "Google OAuth https URL",
            PopupUrlAction.OPEN_EXTERNAL,
            PopupWindowHandler.classifyPopupUrl(
                "https://accounts.google.com/o/oauth2/v2/auth?client_id=abc&scope=openid%20email",
            ),
        )
        assertEq(
            "HTTP external URL",
            PopupUrlAction.OPEN_EXTERNAL,
            PopupWindowHandler.classifyPopupUrl("http://example.com/callback?code=123#frag"),
        )
        assertEq(
            "HTTPS URL with pipe in query",
            PopupUrlAction.OPEN_EXTERNAL,
            PopupWindowHandler.classifyPopupUrl("https://example.com/auth?scope=a|b"),
        )
        assertEq(
            "HTTPS uppercase scheme",
            PopupUrlAction.OPEN_EXTERNAL,
            PopupWindowHandler.classifyPopupUrl("HTTPS://github.com/login"),
        )
    }

    private fun testBlockedUnsafePopupUrls() {
        val blocked = arrayOf(
            null,
            "",
            "   ",
            "file:///etc/passwd",
            "file:///data/user/0/com.paragrav/files/.gemini/token",
            "FILE://localhost/etc/hosts",
            "javascript:alert(1)",
            "JavaScript:void(0)",
            "data:text/html,<script>alert(1)</script>",
            "content://com.paragrav.fileprovider/secret",
            "intent://scan/#Intent;scheme=zxing;end",
            "blob:https://127.0.0.1:45257/uuid",
            "about:srcdoc",
            "ftp://example.com/file",
            "https://user:pass@accounts.google.com/login",
            "https://accounts.google.com@evil.example/phish",
            "https://",
            "https:///no-host",
            "https:example.com",
            "https://example.com/\r\nX-Injected: 1",
            "https://evil.com/a\r\n",
            "\r\nhttps://evil.com/",
            "https://example.com/path?a=1\r\n",
            "\u0000https://evil.com/",
            "https://evil.com/\u0000",
            "\thttps://evil.com/",
            "https://example.com/path\u0000evil",
            "https://bad host/path",
        )

        for (url in blocked) {
            assertEq(
                "blocked url=$url",
                PopupUrlAction.BLOCK,
                PopupWindowHandler.classifyPopupUrl(url),
            )
        }
    }

    @Test
    fun runSuite() {
        passed = 0
        testAllowedBlankAndExternalUrls()
        testBlockedUnsafePopupUrls()
        println("PopupWindowHandlerTest: ALL $passed ASSERTIONS PASSED")
    }

    companion object {
        @JvmStatic
        fun main(args: Array<String>) {
            PopupWindowHandlerTest().runSuite()
        }
    }
}

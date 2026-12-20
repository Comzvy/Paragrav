package com.paragrav.log

import org.junit.Test

/**
 * Pure-JVM unit tests for [LogRedactor] verifying parity with
 * `rust/libagy_native/src/redact.rs::redact_log`: `-`/`_`
 * prefixed keys/headers, quoted/JSON values, Bearer tokens, preservation
 * of benign text, plus circular ring buffer wrap-around invariants.
 */
class LogRedactorTest {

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

    private fun testNullAndEmpty() {
        assertEq("null returns null", null, LogRedactor.redact(null))
        assertEq("empty returns empty", "", LogRedactor.redact(""))
        assertEq("redactJava null", null, LogRedactor.redactJava(null))
        assertEq("redactJava empty", "", LogRedactor.redactJava(""))
    }

    private fun testPrefixedHeadersAndSecretKeys() {
        val cases = arrayOf(
            arrayOf("X-API-Key: sk-live-98765", "sk-live-98765"),
            arrayOf("X-Auth-Token: auth_tok_abc123", "auth_tok_abc123"),
            arrayOf("X-CSRF-Token: csrf_val_456", "csrf_val_456"),
            arrayOf("Set-Cookie: sid=deadbeef; HttpOnly; Path=/", "deadbeef"),
            arrayOf("Cookie: session=cafe1234", "cafe1234"),
            arrayOf("Authorization: Bearer ya29.abc+123/456==", "ya29.abc+123/456=="),
            arrayOf("Proxy-Authorization: Basic dXNlcjpwYXNz", "dXNlcjpwYXNz"),
            arrayOf("using Bearer eyJhbGciOiJIUzI1NiJ9.a+b/c==", "eyJhbGciOiJIUzI1NiJ9.a+b/c=="),
            arrayOf("google_api_key=AIzaSyTestSecret999", "AIzaSyTestSecret999"),
            arrayOf("my_secret=super_secret_val", "super_secret_val"),
            arrayOf("my_secret='single_quoted_val'", "single_quoted_val"),
            arrayOf("db_password=\"hunter2\"", "hunter2"),
            arrayOf("oauth_client_secret: cs-xyz789", "cs-xyz789"),
            arrayOf("access_token=at_111 refresh-token=rt_222 id_token=it_333", "at_111"),
            arrayOf("device_code=dc_1 code_verifier=cv_2 session_state=ss_3 passwd=pw_4", "cv_2"),
            arrayOf("password=\"my secret with spaces\"", "spaces"),
            arrayOf("secret_key='another spaced secret'", "spaced"),
            arrayOf("Set-Cookie: sid=topsecret1; Expires=Wed, 21 Oct 2026 07:28:00 GMT; sid2=leaked2", "leaked2"),
            arrayOf("leaked openai sk-proj-abcdefghijklmnop12345678", "abcdefghijklmnop12345678"),
            arrayOf("leaked google AIzaSyAbCdEfGhIjKlMnOpQrStUvWx", "AIzaSyAbCdEfGhIjKlMnOpQrStUvWx"),
            arrayOf("leaked github ghp_0123456789abcdef0123456789", "ghp_0123456789abcdef0123456789"),
            arrayOf("leaked hf hf_AbCdEfGhIjKlMnOpQrStUvWxYz", "hf_AbCdEfGhIjKlMnOpQrStUvWxYz")
        )

        for (tc in cases) {
            val input = tc[0]
            val leaked = tc[1]
            val out = LogRedactor.redactJava(input)!!
            assertFalse("redactJava leaked $leaked in $out", out.contains(leaked))
            assertTrue("redactJava missing <redacted> in $out", out.contains("<redacted>"))

            val viaPublic = LogRedactor.redact(input)!!
            assertFalse("redact leaked $leaked in $viaPublic", viaPublic.contains(leaked))
            assertTrue("redact missing <redacted> in $viaPublic", viaPublic.contains("<redacted>"))
        }

        // Java fallback also redacts nested Bearer token under a non-Authorization secret header
        val nestedBearer = LogRedactor.redactJava("X-Auth-Token: Bearer tok_nested_999")!!
        assertFalse("redactJava nested Bearer redacted", nestedBearer.contains("tok_nested_999"))
        assertTrue("redactJava nested Bearer marker", nestedBearer.contains("<redacted>"))

        // Verify multi-secret line redacts every token
        val multi = LogRedactor.redactJava("access_token=at_111 refresh-token=rt_222 id_token=it_333")!!
        assertFalse("multi access_token redacted", multi.contains("at_111"))
        assertFalse("multi refresh-token redacted", multi.contains("rt_222"))
        assertFalse("multi id_token redacted", multi.contains("it_333"))

        // JSON payload parity with rust/libagy_native/src/redact.rs
        val jsonIn = "{\"X-API-Key\": \"sk-1\", \"google_api_key\": \"gk-2\", " +
            "\"my_secret\": \"ms-3\", \"Set-Cookie\": \"sid=4\", \"status\": \"ok\"}"
        val jsonOut = LogRedactor.redactJava(jsonIn)!!
        for (leaked in arrayOf("sk-1", "gk-2", "ms-3", "sid=4")) {
            assertFalse("json leaked $leaked in $jsonOut", jsonOut.contains(leaked))
        }
        assertTrue("json preserved status: ok in $jsonOut", jsonOut.contains("\"status\": \"ok\""))
    }

    private fun testPreservesBenignText() {
        val benign = "status: ok, secretary: Alice, cookies_enabled=true, nonsecret: visible, " +
            "prompt_tokens: 4096, author: Bob, key: value, non-bearer item"
        assertEq("redactJava preserves benign text", benign, LogRedactor.redactJava(benign))
        assertEq("redact preserves benign text", benign, LogRedactor.redact(benign))

        // Whitespace-only header values stay unchanged (exact parity with Rust redact_log)
        val emptyHeaders = arrayOf(
            "cookie:   \n",
            "Authorization:\t  ",
            "Set-Cookie: , status: ok",
            "{\"cookie\":   }"
        )
        for (h in emptyHeaders) {
            assertEq("redactJava preserves empty header $h", h, LogRedactor.redactJava(h))
            assertEq("redact preserves empty header $h", h, LogRedactor.redact(h))
        }
    }

    private fun testRingBufferWrapAround() {
        // LogRingBuffer clamps capacity to >= 50 and wraps oldest entries cleanly.
        val logBuf = LogRingBuffer(10)
        assertEq("empty ring buffer recent size", 0, logBuf.getRecent(10).size)
        for (i in 0 until 75) {
            logBuf.appendLine("line-$i")
        }
        val all = logBuf.getRecent(100)
        assertEq("log ring buffer clamped capacity 50", 50, all.size)
        assertEq("log ring buffer oldest after wrap", "line-25", all[0].text)
        assertEq("log ring buffer newest after wrap", "line-74", all[49].text)
        val tail5 = logBuf.getRecent(5)
        assertEq("log ring buffer tail5 size", 5, tail5.size)
        assertEq("log ring buffer tail5 first", "line-70", tail5[0].text)
        assertEq("log ring buffer tail5 last", "line-74", tail5[4].text)

        // CommandHistory clamps capacity to >= 10 and wraps cleanly.
        val history = CommandHistory(5)
        for (i in 0 until 15) {
            history.record(CommandRecord("cmd-$i", i.toLong(), "echo $i", 0, 1L, "", "", "OK", "test"))
        }
        val recentCmds = history.getRecent(20)
        assertEq("command history clamped capacity 10", 10, recentCmds.size)
        assertEq("command history oldest after wrap", "cmd-5", recentCmds[0].id)
        assertEq("command history newest after wrap", "cmd-14", recentCmds[9].id)
        assertEq("evicted command not found", null, history.getById("cmd-4"))
        assertEq("retained command found", "cmd-12", history.getById("cmd-12")?.id)
    }

    @Test
    fun runSuite() {
        passed = 0
        testNullAndEmpty()
        testPrefixedHeadersAndSecretKeys()
        testPreservesBenignText()
        testRingBufferWrapAround()
        println("LogRedactorTest: ALL $passed ASSERTIONS PASSED")
    }

    companion object {
        @JvmStatic
        fun main(args: Array<String>) {
            LogRedactorTest().runSuite()
        }
    }
}

package com.paragrav.gateway

import org.junit.Test
import java.io.ByteArrayInputStream
import java.io.ByteArrayOutputStream
import java.io.File
import java.io.IOException
import java.io.InputStream
import java.net.InetAddress
import java.net.InetSocketAddress
import java.net.ServerSocket
import java.net.Socket
import java.nio.charset.StandardCharsets
import java.nio.file.Files
import java.util.Arrays

/**
 * Pure-JVM security & protocol unit test suite for [SystemGatewayServer].
 */
class SystemGatewayServerTest {

    private var passed = 0

    private fun assertEq(label: String, expected: Any?, actual: Any?) {
        if (if (expected == null) actual != null else expected != actual) {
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

    private fun assertContains(label: String, needle: String, haystack: String?) {
        if (haystack == null || !haystack.contains(needle)) {
            throw AssertionError("$label: expected <$needle> in <$haystack>")
        }
        passed++
    }

    @Throws(Exception::class)
    private fun testChunkedDecoderBounds() {
        // 1. Valid multi-chunk body
        val validChunked = "5\r\nhello\r\n6;ext=1\r\n world\r\n0\r\nX-Trailer: ok\r\n\r\n"
        val decoded = SystemGatewayServer.readRequestBodyBytes(
            ByteArrayInputStream(validChunked.toByteArray(StandardCharsets.US_ASCII)),
            0,
            true,
        )
        assertEq("valid chunked decode", "hello world", String(decoded, StandardCharsets.UTF_8))

        // 1b. Large chunk (>16KiB buffer) exercises reusable chunk buffer + direct ByteArrayOutputStream
        val largePart = "A".repeat(20_000)
        val tailPart = "Z".repeat(4_321)
        val largeChunked = "${java.lang.Integer.toHexString(largePart.length)}\r\n$largePart\r\n" +
            "${java.lang.Integer.toHexString(tailPart.length)}\r\n$tailPart\r\n0\r\n\r\n"
        val largeDecoded = SystemGatewayServer.readRequestBodyBytes(
            ByteArrayInputStream(largeChunked.toByteArray(StandardCharsets.US_ASCII)),
            0,
            true,
        )
        assertEq("large multi-chunk decode length", largePart.length + tailPart.length, largeDecoded.size)
        assertEq("large multi-chunk decode content", largePart + tailPart, String(largeDecoded, StandardCharsets.UTF_8))

        // 2. Negative chunk size must throw IOException (not NegativeArraySizeException)
        val badChunked = arrayOf(
            "-1\r\n\r\n",
            "-10\r\n0123456789abcdef\r\n0\r\n\r\n",
            "-80000000\r\n0\r\n\r\n",
            // Integer overflow attempt: 16 bytes read + 0x7fffffff would wrap negative in int addition
            "10\r\n0123456789abcdef\r\n7fffffff\r\nabcd\r\n0\r\n\r\n",
            // Exceeds 64 MiB limit (v2.42.0 2000px composer image headroom)
            "4000001\r\nabcd\r\n0\r\n\r\n",
            // Non-hex garbage
            "zzzz\r\n0\r\n\r\n",
        )
        assertEq("MAX_BODY_BYTES aligned to 64 MiB", 64 * 1024 * 1024, SystemGatewayServer.MAX_BODY_BYTES)
        for (i in badChunked.indices) {
            var threwIo = false
            try {
                SystemGatewayServer.readRequestBodyBytes(
                    ByteArrayInputStream(badChunked[i].toByteArray(StandardCharsets.US_ASCII)),
                    0,
                    true,
                )
            } catch (_: IOException) {
                threwIo = true
            }
            assertTrue("bad chunked payload #$i throws IOException", threwIo)
        }
    }

    private fun testOriginAndAuthHelpers() {
        assertTrue("gateway root requires auth", SystemGatewayServer.isGatewayAuthRequiredPath("/gateway"))
        assertTrue("gateway status requires auth", SystemGatewayServer.isGatewayAuthRequiredPath("/gateway/status"))
        assertTrue("gateway logs requires auth", SystemGatewayServer.isGatewayAuthRequiredPath("/gateway/logs"))
        assertTrue(
            "gateway commands requires auth",
            SystemGatewayServer.isGatewayAuthRequiredPath("/gateway/commands?limit=5"),
        )
        assertTrue("gateway crash requires auth", SystemGatewayServer.isGatewayAuthRequiredPath("/gateway/crash"))
        // V1: inference and model-discovery routes are gated exactly like /gateway*.
        assertTrue("/v1/models requires gateway token", SystemGatewayServer.isGatewayAuthRequiredPath("/v1/models"))
        assertTrue("/models requires gateway token", SystemGatewayServer.isGatewayAuthRequiredPath("/models"))
        assertTrue(
            "/v1/chat/completions requires gateway token",
            SystemGatewayServer.isGatewayAuthRequiredPath("/v1/chat/completions"),
        )
        assertTrue(
            "/chat/completions requires gateway token",
            SystemGatewayServer.isGatewayAuthRequiredPath("/chat/completions"),
        )
        assertTrue("/v1/messages requires gateway token", SystemGatewayServer.isGatewayAuthRequiredPath("/v1/messages"))
        assertTrue("/messages requires gateway token", SystemGatewayServer.isGatewayAuthRequiredPath("/messages"))
        assertTrue(
            "/v1beta/models requires gateway token",
            SystemGatewayServer.isGatewayAuthRequiredPath("/v1beta/models"),
        )
        assertTrue(
            "/v1beta/models/gemini:generateContent requires gateway token",
            SystemGatewayServer.isGatewayAuthRequiredPath("/v1beta/models/gemini-2.5-flash:generateContent"),
        )
        assertTrue(
            "query string does not bypass the gate",
            SystemGatewayServer.isGatewayAuthRequiredPath("/v1/models?pageSize=100"),
        )
        assertFalse(
            "/cloudcode/s1 does not require gateway token",
            SystemGatewayServer.isGatewayAuthRequiredPath("/cloudcode/s1"),
        )
        // Bare /v1 is the inference surface root, so it is gated as well.
        assertTrue("bare /v1 requires gateway token", SystemGatewayServer.isGatewayAuthRequiredPath("/v1"))
        assertTrue("bare /v1beta requires gateway token", SystemGatewayServer.isGatewayAuthRequiredPath("/v1beta"))

        val clean = LinkedHashMap<String, String>()
        clean["Host"] = "127.0.0.1:45260"
        assertFalse("no origin allowed", SystemGatewayServer.hasNonEmptyOriginHeader(clean))

        val withOrigin = LinkedHashMap<String, String>()
        withOrigin["Origin"] = "https://evil.example"
        assertTrue("non-empty Origin detected", SystemGatewayServer.hasNonEmptyOriginHeader(withOrigin))

        val lowerOrigin = LinkedHashMap<String, String>()
        lowerOrigin["origin"] = "null"
        assertTrue("lowercase Origin: null detected", SystemGatewayServer.hasNonEmptyOriginHeader(lowerOrigin))

        val t1 = SystemGatewayServer.generateHexToken(32)
        val t2 = SystemGatewayServer.generateHexToken(32)
        assertEq("256-bit hex length", 64, t1.length)
        assertTrue("lowercase hex alphabet", t1.all { it in '0'..'9' || it in 'a'..'f' })
        assertFalse("random tokens differ", t1 == t2)
        assertTrue("constantTimeEquals match", SystemGatewayServer.constantTimeEquals(t1, String(t1.toCharArray())))
        assertFalse("constantTimeEquals mismatch", SystemGatewayServer.constantTimeEquals(t1, t2))
        assertFalse("constantTimeEquals null", SystemGatewayServer.constantTimeEquals(t1, null))

        // V1: MessageDigest.isEqual based comparison, including the unequal-length case.
        assertTrue("matchesGatewayToken match", SystemGatewayServer.matchesGatewayToken(t1, String(t1.toCharArray())))
        assertFalse("matchesGatewayToken mismatch", SystemGatewayServer.matchesGatewayToken(t1, t2))
        assertFalse("matchesGatewayToken null provided", SystemGatewayServer.matchesGatewayToken(t1, null))
        assertFalse("matchesGatewayToken null expected", SystemGatewayServer.matchesGatewayToken(null, t1))
        assertFalse("matchesGatewayToken prefix", SystemGatewayServer.matchesGatewayToken(t1, t1.substring(1)))
        assertFalse("matchesGatewayToken empty", SystemGatewayServer.matchesGatewayToken(t1, ""))
    }

    @Throws(Exception::class)
    private fun testFallbackPortCandidatesAvoidRemoteRelay() {
        val checkedPreferred = intArrayOf(45260, 45261, 45262, 45264, 45266, 45268, 50000)
        for (preferred in checkedPreferred) {
            val candidates = SystemGatewayServer.buildBindPortCandidates(preferred)
            assertTrue("candidates non-empty for $preferred", candidates.size >= 2)
            assertEq("last candidate is ephemeral 0 for $preferred", 0, candidates[candidates.size - 1])
            for (c in candidates) {
                assertFalse("candidate for $preferred never collides with 45262", c == 45262)
                assertFalse("candidate for $preferred never collides with 45264", c == 45264)
            }
        }

        val defaultCandidates = SystemGatewayServer.buildBindPortCandidates(SystemGatewayServer.DEFAULT_PORT)
        assertEq(
            "default candidates exact sequence",
            "[45260, 45266, 45268, 0]",
            Arrays.toString(defaultCandidates),
        )

        val ephemeralCandidates = SystemGatewayServer.buildBindPortCandidates(0)
        assertEq("ephemeral candidates exact sequence", "[0]", Arrays.toString(ephemeralCandidates))

        // Verify live fallback + synchronous bind & state file publish before start() returns
        val tmpDir = createTempDir("agy-gw-fallback-")
        val logsDir = File(tmpDir, "logs")
        assertTrue("mkdir logs", logsDir.mkdirs())
        val portFile = File(logsDir, "gateway.port")
        val tokenFile = File(logsDir, "gateway.token")
        // Seed a stale port from a prior run to ensure start() overwrites it synchronously.
        Files.write(portFile.toPath(), "45262\n".toByteArray(StandardCharsets.UTF_8))

        val blocker = ServerSocket()
        var server: SystemGatewayServer? = null
        try {
            blocker.reuseAddress = true
            blocker.bind(InetSocketAddress(InetAddress.getByName("127.0.0.1"), 0), 10)
            val occupiedPort = blocker.localPort

            server = SystemGatewayServer(tmpDir, null, null, occupiedPort)
            server.start()

            // ZERO polling: start() must complete bind + token/port publish before returning.
            assertTrue("server ready immediately after start()", server.isReady())
            assertTrue("gateway.token written before start() returns", tokenFile.isFile)
            assertTrue("gateway.port written before start() returns", portFile.isFile)

            val boundPort = server.getPort()
            assertTrue("fallback bound port > 0", boundPort > 0)
            assertFalse("fallback port differs from occupied port", boundPort == occupiedPort)
            assertFalse("fallback port never collides with 45262", boundPort == 45262)
            assertFalse("fallback port never collides with 45264", boundPort == 45264)

            val writtenPort = String(Files.readAllBytes(portFile.toPath()), StandardCharsets.UTF_8).trim().toInt()
            val writtenToken = String(Files.readAllBytes(tokenFile.toPath()), StandardCharsets.UTF_8).trim()
            assertEq("gateway.port immediately matches bound fallback port", boundPort, writtenPort)
            assertEq("gateway.token immediately matches server token", server.getGatewayToken(), writtenToken)

            // Confirm bound socket is actively accepting requests immediately after start() returns.
            val resp = sendRawHttp(
                boundPort,
                "GET /gateway/status HTTP/1.1\r\nHost: 127.0.0.1:$boundPort" +
                    "\r\nX-Agy-Gateway-Token: $writtenToken\r\n\r\n",
            )
            assertContains("fallback server serves 200 OK immediately", "HTTP/1.1 200 OK", resp)
        } finally {
            server?.stop()
            try {
                blocker.close()
            } catch (_: IOException) {
            }
            deleteRecursive(tmpDir)
        }
    }

    @Throws(Exception::class)
    private fun testLiveGatewayAuthAndOriginBlocking() {
        val tmpDir = createTempDir("agy-gw-test-")
        val server = SystemGatewayServer(tmpDir, null, null, 0)
        try {
            server.start()
            val tokenFile = File(tmpDir, "logs/gateway.token")
            val portFile = File(tmpDir, "logs/gateway.port")
            assertTrue("server isReady() immediately after start()", server.isReady())
            assertTrue("gateway.port written immediately before start() returns", portFile.isFile)
            assertTrue("gateway.token written immediately before start() returns", tokenFile.isFile)

            val port = String(Files.readAllBytes(portFile.toPath()), StandardCharsets.UTF_8).trim().toInt()
            val token = String(Files.readAllBytes(tokenFile.toPath()), StandardCharsets.UTF_8).trim()
            assertEq("token file matches server token", server.getGatewayToken(), token)
            assertEq("token length is 64 hex chars", 64, token.length)
            assertTrue("bound port > 0", port > 0)

            // 1. Unauthenticated /gateway* requests return 401
            val protectedReqs = arrayOf(
                "GET /gateway/status HTTP/1.1\r\nHost: 127.0.0.1:$port\r\n\r\n",
                "GET /gateway/logs HTTP/1.1\r\nHost: 127.0.0.1:$port\r\n\r\n",
                "GET /gateway/commands HTTP/1.1\r\nHost: 127.0.0.1:$port\r\n\r\n",
                "GET /gateway/crash HTTP/1.1\r\nHost: 127.0.0.1:$port\r\n\r\n",
                "POST /gateway HTTP/1.1\r\nHost: 127.0.0.1:$port\r\nContent-Length: 2\r\n\r\n{}",
            )
            for (rawReq in protectedReqs) {
                val resp = sendRawHttp(port, rawReq)
                assertContains("401 without token", "HTTP/1.1 401 Unauthorized", resp)
            }

            // 1b. V1: /v1* inference and model-discovery routes must 401 without the token,
            // and must be reachable (not 401) once the correct token is presented.
            val v1Protected = arrayOf(
                "GET /v1/models HTTP/1.1\r\nHost: 127.0.0.1:$port\r\n\r\n",
                "GET /v1beta/models HTTP/1.1\r\nHost: 127.0.0.1:$port\r\n\r\n",
                "POST /v1/chat/completions HTTP/1.1\r\nHost: 127.0.0.1:$port\r\nContent-Length: 2\r\n\r\n{}",
                "POST /v1/messages HTTP/1.1\r\nHost: 127.0.0.1:$port\r\nContent-Length: 2\r\n\r\n{}",
                "POST /v1beta/models/gemini-2.5-flash:generateContent HTTP/1.1\r\nHost: 127.0.0.1:$port\r\nContent-Length: 2\r\n\r\n{}",
            )
            for (rawReq in v1Protected) {
                val resp = sendRawHttp(port, rawReq)
                assertContains("v1 route 401 without token", "HTTP/1.1 401 Unauthorized", resp)
                assertFalse("v1 route leaks no model list", resp.contains("\"object\":\"list\""))
            }

            // Wrong token is rejected on the v1 surfaces too.
            val badV1 = sendRawHttp(
                port,
                "GET /v1/models HTTP/1.1\r\nHost: 127.0.0.1:$port\r\nX-Agy-Gateway-Token: deadbeef\r\n\r\n",
            )
            assertContains("v1 401 on wrong token", "HTTP/1.1 401 Unauthorized", badV1)

            // Bearer form of the same token is accepted (core-side clients).
            val bearerV1 = sendRawHttp(
                port,
                "GET /gateway/status HTTP/1.1\r\nHost: 127.0.0.1:$port\r\nAuthorization: Bearer $token\r\n\r\n",
            )
            assertContains("200 with bearer token", "HTTP/1.1 200 OK", bearerV1)

            // Valid gateway token header reaches model-discovery routes; missing/wrong credentials stay fail-closed (401).
            val modelsOk = sendRawHttp(
                port,
                "GET /v1/models HTTP/1.1\r\nHost: 127.0.0.1:$port\r\nX-Agy-Gateway-Token: $token\r\n\r\n",
            )
            assertContains("200 on /v1/models with gateway header", "HTTP/1.1 200 OK", modelsOk)
            assertContains("/v1/models lists object", "\"object\":\"list\"", modelsOk)

            val genAiModelsOk = sendRawHttp(
                port,
                "GET /v1beta/models HTTP/1.1\r\nHost: 127.0.0.1:$port\r\nX-Agy-Gateway-Token: $token\r\n\r\n",
            )
            assertContains("200 on /v1beta/models with gateway header", "HTTP/1.1 200 OK", genAiModelsOk)
            assertContains("/v1beta/models lists models", "\"models\"", genAiModelsOk)

            val bearerModels = sendRawHttp(
                port,
                "GET /v1/models HTTP/1.1\r\nHost: 127.0.0.1:$port\r\nAuthorization: Bearer $token\r\n\r\n",
            )
            assertContains("200 on /v1/models with bearer", "HTTP/1.1 200 OK", bearerModels)

            val googKeyModels = sendRawHttp(
                port,
                "GET /v1beta/models HTTP/1.1\r\nHost: 127.0.0.1:$port\r\nx-goog-api-key: $token\r\n\r\n",
            )
            assertContains("200 on /v1beta/models with x-goog-api-key", "HTTP/1.1 200 OK", googKeyModels)

            val wrongGoogKeyHost = sendRawHttp(
                port,
                "GET /v1beta/models HTTP/1.1\r\nHost: 127.0.0.1:$port\r\nx-goog-api-key: deadbeef\r\n\r\n",
            )
            assertContains("401 on wrong x-goog-api-key", "HTTP/1.1 401 Unauthorized", wrongGoogKeyHost)

            val wrongBearerHost = sendRawHttp(
                port,
                "GET /v1/models HTTP/1.1\r\nHost: 127.0.0.1:$port\r\nAuthorization: Bearer deadbeef\r\n\r\n",
            )
            assertContains("401 on wrong bearer", "HTTP/1.1 401 Unauthorized", wrongBearerHost)

            // An empty token file must fail closed instead of authorizing everyone.
            val unreadable = SystemGatewayServer(File(tmpDir, "no-such-dir"), null, null, 0)
            assertFalse(
                "fail-closed when token is unpublished",
                unreadable.isAuthorizedGatewayRequest(null, null, null),
            )
            assertFalse(
                "fail-closed rejects empty token",
                unreadable.isAuthorizedGatewayRequest("", "", ""),
            )

            // 2. Wrong token returns 401
            val badTokResp = sendRawHttp(
                port,
                "GET /gateway/status HTTP/1.1\r\nHost: 127.0.0.1:$port\r\nX-Agy-Gateway-Token: deadbeef\r\n\r\n",
            )
            assertContains("401 on wrong token", "HTTP/1.1 401 Unauthorized", badTokResp)

            // 3. Valid token succeeds on /gateway/status
            val okResp = sendRawHttp(
                port,
                "GET /gateway/status HTTP/1.1\r\nHost: 127.0.0.1:$port\r\nX-Agy-Gateway-Token: $token\r\n\r\n",
            )
            assertContains("200 on valid token", "HTTP/1.1 200 OK", okResp)
            assertContains("status online", "\"status\":\"online\"", okResp)

            val unauthConnect = sendRawHttp(
                port,
                "CONNECT example.com:443 HTTP/1.1\r\nHost: example.com:443\r\n\r\n",
            )
            assertContains("401 on CONNECT without gateway token", "HTTP/1.1 401 Unauthorized", unauthConnect)
            val unauthAbs = sendRawHttp(
                port,
                "GET http://example.com/ HTTP/1.1\r\nHost: example.com\r\n\r\n",
            )
            assertContains("401 on absolute-URI without gateway token", "HTTP/1.1 401 Unauthorized", unauthAbs)
            val authConnect = sendRawHttp(
                port,
                "CONNECT 127.0.0.1:1 HTTP/1.1\r\nHost: 127.0.0.1:1\r\nX-Agy-Gateway-Token: $token\r\n\r\n",
            )
            assertContains("authenticated CONNECT still SSRF-blocked", "HTTP/1.1 403 Forbidden", authConnect)
            val basic = java.util.Base64.getEncoder().encodeToString("agy:$token".toByteArray(StandardCharsets.US_ASCII))
            val proxyAuthConnect = sendRawHttp(
                port,
                "CONNECT 127.0.0.1:1 HTTP/1.1\r\nHost: 127.0.0.1:1\r\nProxy-Authorization: Basic $basic\r\n\r\n",
            )
            assertContains("CONNECT with Proxy-Authorization still SSRF-blocked", "HTTP/1.1 403 Forbidden", proxyAuthConnect)

            // 4. ANY non-empty Origin header returns 403 across /gateway, /v1/*, /cloudcode/*, and proxy
            val originReqs = arrayOf(
                "GET /gateway/status HTTP/1.1\r\nHost: 127.0.0.1:$port" +
                    "\r\nOrigin: https://evil.com\r\nX-Agy-Gateway-Token: $token\r\n\r\n",
                "POST /v1/chat/completions HTTP/1.1\r\nHost: 127.0.0.1:$port" +
                    "\r\nOrigin: https://evil.com\r\nContent-Length: 2\r\n\r\n{}",
                "POST /cloudcode/s1 HTTP/1.1\r\nHost: 127.0.0.1:$port" +
                    "\r\nOrigin: null\r\nContent-Length: 2\r\n\r\n{}",
                "CONNECT example.com:443 HTTP/1.1\r\nHost: example.com:443\r\nOrigin: https://evil.com\r\n\r\n",
                // Duplicate Origin header (non-empty followed by empty) must still be blocked
                "GET /gateway/status HTTP/1.1\r\nHost: 127.0.0.1:$port" +
                    "\r\nOrigin: https://evil.com\r\nOrigin: \r\nX-Agy-Gateway-Token: $token\r\n\r\n",
            )
            for (i in originReqs.indices) {
                val resp = sendRawHttp(port, originReqs[i])
                assertContains("403 on Origin req #$i", "HTTP/1.1 403 Forbidden", resp)
            }

            // 5. Oversized Content-Length (>64 MiB) returns clean HTTP 413 Payload Too Large JSON
            val oversizedLen = SystemGatewayServer.MAX_BODY_BYTES.toLong() + 1L
            val tooLargeResp = sendRawHttp(
                port,
                "POST /gateway HTTP/1.1\r\nHost: 127.0.0.1:$port\r\n" +
                    "X-Agy-Gateway-Token: $token\r\nContent-Length: $oversizedLen\r\n\r\n",
            )
            assertContains("413 on oversized Content-Length", "HTTP/1.1 413 Payload Too Large", tooLargeResp)
            assertContains("413 body reports payload too large", "payload too large", tooLargeResp)

            // 6. C3: /cloudcode requires derived k<32-hex> path token; unauthenticated / wrong token -> 401
            val unauthCloudCode = sendRawHttp(
                port,
                "POST /cloudcode/s1/v1internal:generateContent HTTP/1.1\r\nHost: 127.0.0.1:$port\r\nContent-Length: 2\r\n\r\n{}",
            )
            assertContains("401 on unauthenticated /cloudcode/s1", "HTTP/1.1 401 Unauthorized", unauthCloudCode)
            val badTokCloudCode = sendRawHttp(
                port,
                "POST /cloudcode/k00000000000000000000000000000000/s1/v1internal:generateContent HTTP/1.1\r\nHost: 127.0.0.1:$port\r\nContent-Length: 2\r\n\r\n{}",
            )
            assertContains("401 on wrong /cloudcode path token", "HTTP/1.1 401 Unauthorized", badTokCloudCode)
            val derived = SystemGatewayServer.deriveCloudCodePathToken(token)
            assertEq(
                "stripAndValidateCloudCodePath strips derived token and preserves query",
                "/cloudcode/s1/v1internal:streamGenerateContent?alt=sse",
                SystemGatewayServer.stripAndValidateCloudCodePath(
                    "/cloudcode/$derived/s1/v1internal:streamGenerateContent?alt=sse",
                    derived,
                ),
            )
        } finally {
            server.stop()
            deleteRecursive(tmpDir)
        }
    }

    @Throws(IOException::class)
    private fun sendRawHttp(port: Int, rawReq: String): String {
        Socket(InetAddress.getByName("127.0.0.1"), port).use { s ->
            s.soTimeout = 3000
            val out = s.getOutputStream()
            out.write(rawReq.toByteArray(StandardCharsets.US_ASCII))
            out.flush()
            val input = s.getInputStream()
            val baos = ByteArrayOutputStream()
            val buf = ByteArray(4096)
            while (true) {
                val n = input.read(buf)
                if (n == -1) break
                baos.write(buf, 0, n)
            }
            return String(baos.toByteArray(), StandardCharsets.UTF_8)
        }
    }

    @Throws(IOException::class)
    private fun createTempDir(prefix: String): File {
        val candidates = arrayOf(
            System.getProperty("java.io.tmpdir"),
            System.getenv("TMPDIR"),
            "/data/user/0/com.paragrav/cache",
        )
        for (dir in candidates) {
            if (!dir.isNullOrEmpty()) {
                val f = File(dir)
                if (f.isDirectory && f.canWrite()) {
                    return Files.createTempDirectory(f.toPath(), prefix).toFile()
                }
            }
        }
        return Files.createTempDirectory(prefix).toFile()
    }

    private fun deleteRecursive(f: File?) {
        if (f == null || !f.exists()) return
        if (f.isDirectory) {
            val children = f.listFiles()
            if (children != null) {
                for (child in children) {
                    deleteRecursive(child)
                }
            }
        }
        f.delete()
    }

    @Throws(Exception::class)
    private fun testBufferedInputStreamHygiene() {
        val body = """{"command":"system_info","payload":{}}"""
        val trailing = "TRAILING_TUNNEL_BYTES_0123456789"
        val rawHttp = "POST /gateway HTTP/1.1\r\n" +
            "Host: 127.0.0.1:45260\r\n" +
            "User-Agent: AgyTestClient/1.0\r\n" +
            "Content-Type: application/json\r\n" +
            "Content-Length: ${body.length}\r\n" +
            "X-Agy-Gateway-Token: 0123456789abcdef\r\n" +
            "\r\n" +
            body +
            trailing
        val wireBytes = rawHttp.toByteArray(StandardCharsets.UTF_8)
        val singleByteReads = intArrayOf(0)
        val bulkReads = intArrayOf(0)

        val countingRaw = object : InputStream() {
            var pos = 0

            override fun read(): Int {
                singleByteReads[0]++
                return if (pos < wireBytes.size) (wireBytes[pos++].toInt() and 0xFF) else -1
            }

            override fun read(b: ByteArray, off: Int, len: Int): Int {
                bulkReads[0]++
                if (pos >= wireBytes.size) {
                    return -1
                }
                val n = minOf(len, wireBytes.size - pos)
                System.arraycopy(wireBytes, pos, b, off, n)
                pos += n
                return n
            }
        }

        val buffered = SystemGatewayServer.wrapClientInput(countingRaw)
        assertTrue(
            "wrapClientInput avoids double-wrapping",
            SystemGatewayServer.wrapClientInput(buffered) === buffered,
        )

        val reqLine = SystemGatewayServer.readHeaderLine(buffered)
        assertEq("buffered reqLine", "POST /gateway HTTP/1.1", reqLine)
        var headerCount = 0
        while (true) {
            val line = SystemGatewayServer.readHeaderLine(buffered)
            if (line == null || line.isEmpty()) break
            headerCount++
        }
        assertEq("parsed all 5 headers", 5, headerCount)

        val decodedBody = SystemGatewayServer.readRequestBodyBytes(buffered, body.length, false)
        assertEq("exact body via buffered stream", body, String(decodedBody, StandardCharsets.UTF_8))

        // Verify trailing bytes buffered after headers/body remain intact on the same stream
        val restBuf = ByteArray(trailing.length)
        var got = 0
        while (got < restBuf.size) {
            val r = buffered.read(restBuf, got, restBuf.size - got)
            if (r == -1) break
            got += r
        }
        assertEq(
            "trailing bytes preserved on same buffered stream",
            trailing,
            String(restBuf, 0, got, StandardCharsets.UTF_8),
        )
        assertEq("zero single-byte syscalls on underlying socket stream", 0, singleByteReads[0])
        assertTrue("bulk reads bounded (<=2, got ${bulkReads[0]})", bulkReads[0] in 1..2)
    }

    @Test
    fun runSuite() {
        passed = 0
        testChunkedDecoderBounds()
        testOriginAndAuthHelpers()
        testBufferedInputStreamHygiene()
        testFallbackPortCandidatesAvoidRemoteRelay()
        testLiveGatewayAuthAndOriginBlocking()
        println("SystemGatewayServerTest: ALL $passed ASSERTIONS PASSED")
    }

    companion object {
        @JvmStatic
        fun main(args: Array<String>) {
            SystemGatewayServerTest().runSuite()
        }
    }
}

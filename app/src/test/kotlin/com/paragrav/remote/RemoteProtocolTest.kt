package com.paragrav.remote

import org.json.JSONObject
import org.junit.Test
import java.io.BufferedReader
import java.io.ByteArrayInputStream
import java.io.ByteArrayOutputStream
import java.io.File
import java.io.IOException
import java.io.InputStreamReader
import java.net.InetAddress
import java.net.ServerSocket
import java.net.Socket
import java.nio.charset.StandardCharsets
import java.nio.file.Files
import java.util.Locale
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicInteger
import javax.net.ssl.SSLSocketFactory

/**
 * Pure-JVM unit & integration test suite for the Native Remote Desktop protocol layer.
 * Supports both JUnit 4 (`@Test`) and standalone JVM `main(args)` (`--pure-jvm` preserved).
 */
class RemoteProtocolTest {

    @Test
    @Throws(Exception::class)
    fun runSuite() {
        runInternal(false)
    }

    companion object {
        private var passed = 0

        @JvmStatic
        @Throws(Exception::class)
        fun main(args: Array<String>) {
            val pureJvmOnly = args.isNotEmpty() && "--pure-jvm" == args[0]
            runInternal(pureJvmOnly)
        }

        @Throws(Exception::class)
        private fun runInternal(pureJvmOnly: Boolean) {
            passed = 0
            testBase64Roundtrip()
            testWebSocketAcceptKey()
            testWebSocketFramesSmallMediumLargeAndFragmented()
            testSseAndJsonArrayStreamParsing()
            testErrorCodeMapping()
            testLoopbackWebSocketHandshakeAndEcho()
            testRemoteRelayServerBootAuthAndHostOrigin()
            testRemoteRelayServerFullWebIndexAssetsAndStreamUpstreamError()
            if (!pureJvmOnly) {
                testRelayFallbackOn401AndExpiryParsing()
                testStreamTimeoutKeepAliveAndCommittedResponseGuard()
                testOAuthClientExtractionAndDirectRefresh()
                testOAuthRefreshRotationAndTransientRetry()
            }
            println("PASS: RemoteProtocolTest ($passed assertions)")
        }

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

        private fun assertBytesEq(label: String, expected: ByteArray?, actual: ByteArray?) {
            if (!expected.contentEquals(actual)) {
                throw AssertionError(
                    "$label: byte arrays differ (expected len=${expected?.size ?: -1}, actual len=${actual?.size ?: -1})",
                )
            }
            passed++
        }

        private fun testBase64Roundtrip() {
            val empty = ByteArray(0)
            assertEq("b64 empty", "", RelayCodec.base64Encode(empty))
            assertBytesEq("b64 decode empty", empty, RelayCodec.base64Decode(""))

            val sample = "Hello Paragrav Remote Desktop!\u0000\u00ff\u00fe".toByteArray(StandardCharsets.ISO_8859_1)
            val enc = RelayCodec.base64Encode(sample)
            assertBytesEq("b64 roundtrip", sample, RelayCodec.base64Decode(enc))

            // Standard RFC 4648 vectors
            assertEq("b64 f", "Zg==", RelayCodec.base64Encode("f".toByteArray(StandardCharsets.UTF_8)))
            assertEq("b64 fo", "Zm8=", RelayCodec.base64Encode("fo".toByteArray(StandardCharsets.UTF_8)))
            assertEq("b64 foo", "Zm9v", RelayCodec.base64Encode("foo".toByteArray(StandardCharsets.UTF_8)))
            assertEq("b64 foobar", "Zm9vYmFy", RelayCodec.base64Encode("foobar".toByteArray(StandardCharsets.UTF_8)))
            // Whitespace / URL-safe tolerance
            assertBytesEq(
                "b64 whitespace",
                "foobar".toByteArray(StandardCharsets.UTF_8),
                RelayCodec.base64Decode("Zm9v\nYmFy\r\n"),
            )
        }

        private fun testWebSocketAcceptKey() {
            // RFC 6455 Section 1.3 canonical test vector
            val accept = RelayWebSocket.computeAcceptKey("dGhlIHNhbXBsZSBub25jZQ==")
            assertEq("RFC 6455 accept key", "s3pPLMBiTxaQ9kYGzzhZRbK+xOo=", accept)
        }

        private fun buildClientMaskedFrame(
            fin: Boolean,
            opcode: Int,
            payload: ByteArray,
            mask: ByteArray,
        ): ByteArray {
            val out = ByteArrayOutputStream()
            out.write((if (fin) 0x80 else 0x00) or (opcode and 0x0F))
            val len = payload.size
            if (len <= 125) {
                out.write(0x80 or len)
            } else if (len <= 65535) {
                out.write(0x80 or 126)
                out.write((len ushr 8) and 0xFF)
                out.write(len and 0xFF)
            } else {
                out.write(0x80 or 127)
                var shift = 56
                while (shift >= 0) {
                    out.write(((len.toLong() ushr shift) and 0xFFL).toInt())
                    shift -= 8
                }
            }
            out.write(mask, 0, 4)
            for (i in 0 until len) {
                out.write((payload[i].toInt() xor mask[i and 3].toInt()) and 0xFF)
            }
            return out.toByteArray()
        }

        @Throws(IOException::class)
        private fun testWebSocketFramesSmallMediumLargeAndFragmented() {
            val mask = byteArrayOf(0x37, 0xfa.toByte(), 0x21, 0x3d)

            // 1. Small masked text frame
            val smallRaw = buildClientMaskedFrame(
                true,
                RelayWebSocket.OP_TEXT,
                "{\"type\":\"unary\",\"id\":1}".toByteArray(StandardCharsets.UTF_8),
                mask,
            )
            val f1 = RelayWebSocket.readFrame(ByteArrayInputStream(smallRaw))!!
            assertEq("small opcode", RelayWebSocket.OP_TEXT, f1.opcode)
            assertEq("small text", "{\"type\":\"unary\",\"id\":1}", f1.text())

            // 2. Medium (>125 bytes, 16-bit length)
            val medSb = StringBuilder()
            for (i in 0 until 500) medSb.append("abcd")
            val medBytes = medSb.toString().toByteArray(StandardCharsets.UTF_8)
            val medRaw = buildClientMaskedFrame(true, RelayWebSocket.OP_TEXT, medBytes, mask)
            val f2 = RelayWebSocket.readFrame(ByteArrayInputStream(medRaw))!!
            assertEq("medium len", medBytes.size, f2.payload.size)
            assertEq("medium text", medSb.toString(), f2.text())

            // 3. Large (>65535 bytes, 64-bit length)
            val largeBytes = ByteArray(70000) { i -> ('A'.code + (i % 26)).toByte() }
            val largeRaw = buildClientMaskedFrame(true, RelayWebSocket.OP_TEXT, largeBytes, mask)
            val f3 = RelayWebSocket.readFrame(ByteArrayInputStream(largeRaw))!!
            assertBytesEq("large >65KB frame", largeBytes, f3.payload)

            // 4. Fragmented 2-part frame
            val fragStream = ByteArrayOutputStream()
            fragStream.write(
                buildClientMaskedFrame(false, RelayWebSocket.OP_TEXT, "hello ".toByteArray(StandardCharsets.UTF_8), mask),
            )
            fragStream.write(
                buildClientMaskedFrame(true, RelayWebSocket.OP_CONT, "world!".toByteArray(StandardCharsets.UTF_8), mask),
            )
            val f4 = RelayWebSocket.readFrame(ByteArrayInputStream(fragStream.toByteArray()))!!
            assertEq("fragmented opcode", RelayWebSocket.OP_TEXT, f4.opcode)
            assertEq("fragmented text", "hello world!", f4.text())

            // 5. Server writeTextFrame >65KB roundtrip
            val serverOut = ByteArrayOutputStream()
            val largeStr = String(largeBytes, StandardCharsets.UTF_8)
            RelayWebSocket.writeTextFrame(serverOut, largeStr)
            val f5 = RelayWebSocket.readFrame(ByteArrayInputStream(serverOut.toByteArray()))!!
            assertEq("server writeTextFrame >65KB", largeStr, f5.text())

            // 6. Client writeMaskedFrame >65KB chunked masking roundtrip
            val maskedOut = ByteArrayOutputStream()
            RelayWebSocket.writeMaskedFrame(maskedOut, RelayWebSocket.OP_BINARY, largeBytes)
            val f6 = RelayWebSocket.readFrame(ByteArrayInputStream(maskedOut.toByteArray()))!!
            assertEq("masked >65KB opcode", RelayWebSocket.OP_BINARY, f6.opcode)
            assertBytesEq("masked >65KB payload", largeBytes, f6.payload)
        }

        @Throws(IOException::class)
        private fun testSseAndJsonArrayStreamParsing() {
            // SSE stream with multi-line data, keepalive comment, and blank lines
            val sse = ": keepalive\n\n" +
                "data: {\"payload\":\"YQ==\",\"headers\":{\"x-a\":\"1\"}}\n\n" +
                "data: {\"payload\":\n" +
                "data: \"Yg==\"}\n\n"
            val sseChunks = ArrayList<String>()
            RelayCodec.parseSseStream(
                ByteArrayInputStream(sse.toByteArray(StandardCharsets.UTF_8)),
            ) { json -> sseChunks.add(json) }
            assertEq("sse chunk count", 2, sseChunks.size)
            assertTrue("sse chunk 0", sseChunks[0].contains("\"payload\":\"YQ==\""))
            assertTrue("sse chunk 1", sseChunks[1].contains("\"Yg==\""))

            // JSON array stream with nested braces, strings containing braces, and escaped quotes
            val jsonArr = "[\n" +
                "{\"payload\":\"YQ==\",\"headers\":{\"note\":\"a } \\\" { b\"}},\n" +
                "{\"payload\":\"Yg==\",\"nested\":{\"k\":{\"v\":1}}}\n" +
                "]"
            val arrChunks = ArrayList<String>()
            RelayCodec.parseJsonArrayStream(
                ByteArrayInputStream(jsonArr.toByteArray(StandardCharsets.UTF_8)),
            ) { json -> arrChunks.add(json) }
            assertEq("json-array chunk count", 2, arrChunks.size)
            assertTrue("json-array chunk 0", arrChunks[0].contains("\\\" { b"))
            assertTrue("json-array chunk 1", arrChunks[1].contains("\"v\":1"))
        }

        private fun testErrorCodeMapping() {
            assertEq("NOT_FOUND", 5, RelayCodec.mapGoogleStatusToCanonical("NOT_FOUND", 404))
            assertEq("UNAVAILABLE", 14, RelayCodec.mapGoogleStatusToCanonical("UNAVAILABLE", 503))
            assertEq("UNAUTHENTICATED", 16, RelayCodec.mapGoogleStatusToCanonical("UNAUTHENTICATED", 401))
            assertEq("DEADLINE_EXCEEDED", 4, RelayCodec.mapGoogleStatusToCanonical("DEADLINE_EXCEEDED", 504))
            assertEq("http fallback 404", 5, RelayCodec.mapGoogleStatusToCanonical("", 404))
            assertEq("connect unimplemented", 12, RelayCodec.mapConnectCodeToCanonical("unimplemented"))
            assertEq("connect permission_denied", 7, RelayCodec.mapConnectCodeToCanonical("permission_denied"))

            val hdrs = HashMap<String, String>()
            hdrs["Content-Type"] = "application/json"
            hdrs["X-Http-Status"] = "404"
            assertEq("extract upstream status", "404", RelayCodec.extractUpstreamErrorStatus(hdrs))

            val okHdrs = HashMap<String, String>()
            okHdrs["x-http-status"] = "200"
            assertEq("extract upstream ok status", null, RelayCodec.extractUpstreamErrorStatus(okHdrs))
        }

        @Throws(Exception::class)
        private fun testLoopbackWebSocketHandshakeAndEcho() {
            val ss = ServerSocket(0, 8, InetAddress.getByName("127.0.0.1"))
            val port = ss.localPort
            val serverErr = arrayOfNulls<Throwable>(1)
            val server = Thread {
                try {
                    ss.accept().use { s ->
                        val input = s.getInputStream()
                        val out = s.getOutputStream()
                        val br = BufferedReader(InputStreamReader(input, StandardCharsets.US_ASCII))
                        val hdrs = HashMap<String, String>()
                        br.readLine() // request line
                        var line: String?
                        while (br.readLine().also { line = it } != null && line!!.isNotEmpty()) {
                            val cur = line
                            val c = cur.indexOf(':')
                            if (c > 0) {
                                hdrs[cur.substring(0, c).trim().lowercase(Locale.US)] =
                                    cur.substring(c + 1).trim()
                            }
                        }
                        assertTrue("handshake ok", RelayWebSocket.performServerHandshake(out, hdrs))
                        // Read from raw socket stream after handshake
                        val f1 = RelayWebSocket.readFrame(s.getInputStream())
                        if (f1 != null && f1.opcode == RelayWebSocket.OP_PING) {
                            RelayWebSocket.writePongFrame(out, f1.payload)
                        }
                        val f2 = RelayWebSocket.readFrame(s.getInputStream())
                        if (f2 != null && f2.opcode == RelayWebSocket.OP_TEXT) {
                            RelayWebSocket.writeTextFrame(out, "echo:" + f2.text())
                        }
                    }
                } catch (t: Throwable) {
                    serverErr[0] = t
                } finally {
                    try {
                        ss.close()
                    } catch (_: Throwable) {
                    }
                }
            }
            server.start()

            Socket("127.0.0.1", port).use { client ->
                client.soTimeout = 3000
                val cout = client.getOutputStream()
                val cin = client.getInputStream()
                val req = "GET /_agy_relay/ws?token=abc HTTP/1.1\r\n" +
                    "Host: 127.0.0.1:$port\r\n" +
                    "Upgrade: websocket\r\n" +
                    "Connection: Upgrade\r\n" +
                    "Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\n" +
                    "Sec-WebSocket-Version: 13\r\n\r\n"
                cout.write(req.toByteArray(StandardCharsets.US_ASCII))
                cout.flush()

                // Read HTTP 101 response header bytes cleanly without over-buffering
                val respHdr = ByteArrayOutputStream()
                var prev3 = 0
                var prev2 = 0
                var prev1 = 0
                var cur: Int
                while (cin.read().also { cur = it } != -1) {
                    respHdr.write(cur)
                    if (prev3 == '\r'.code && prev2 == '\n'.code && prev1 == '\r'.code && cur == '\n'.code) break
                    prev3 = prev2
                    prev2 = prev1
                    prev1 = cur
                }
                val respStr = String(respHdr.toByteArray(), StandardCharsets.US_ASCII)
                assertTrue("101 Switching Protocols", respStr.contains("101 Switching Protocols"))
                assertTrue("accept header matches", respStr.contains("s3pPLMBiTxaQ9kYGzzhZRbK+xOo="))

                val mask = byteArrayOf(0x11, 0x22, 0x33, 0x44)
                cout.write(buildClientMaskedFrame(true, RelayWebSocket.OP_PING, "hi".toByteArray(StandardCharsets.UTF_8), mask))
                cout.flush()
                val pong = RelayWebSocket.readFrame(cin)!!
                assertEq("pong opcode", RelayWebSocket.OP_PONG, pong.opcode)
                assertEq("pong body", "hi", pong.text())

                cout.write(buildClientMaskedFrame(true, RelayWebSocket.OP_TEXT, "{\"id\":7}".toByteArray(StandardCharsets.UTF_8), mask))
                cout.flush()
                val echo = RelayWebSocket.readFrame(cin)!!
                assertEq("echo opcode", RelayWebSocket.OP_TEXT, echo.opcode)
                assertEq("echo body", "echo:{\"id\":7}", echo.text())
            }
            server.join(3000)
            if (serverErr[0] != null) throw AssertionError("Server error", serverErr[0])
        }

        @Throws(Exception::class)
        private fun testRelayFallbackOn401AndExpiryParsing() {
            // 1. parseExpiryMillis test vectors
            val nanoUtc = RemoteAuthClient.parseExpiryMillis("2026-11-30T06:14:14.852254865Z", 0L)
            assertTrue("parseExpiryMillis nanosecond UTC", nanoUtc > 1_700_000_000_000L)

            val offsetTz = RemoteAuthClient.parseExpiryMillis("2026-11-30T13:14:14.500+07:00", 0L)
            assertEq("parseExpiryMillis +07:00 matches UTC", nanoUtc, offsetTz)

            val epochSec = RemoteAuthClient.parseExpiryMillis(1_796_019_254L, 0L)
            assertEq("parseExpiryMillis epoch seconds", 1_796_019_254_000L, epochSec)

            val protoTs = JSONObject()
            protoTs.put("seconds", 1_796_019_254L)
            assertEq(
                "parseExpiryMillis proto seconds",
                1_796_019_254_000L,
                RemoteAuthClient.parseExpiryMillis(protoTs, 0L),
            )

            // 2. RemoteRelayClient falls back to secondary baseUrl when primary returns 401 after refresh
            val primarySs = ServerSocket(0, 8, InetAddress.getByName("127.0.0.1"))
            val fallbackSs = ServerSocket(0, 8, InetAddress.getByName("127.0.0.1"))
            val primaryHits = IntArray(1)
            val fallbackHits = IntArray(1)

            val tPrimary = Thread {
                try {
                    for (i in 0 until 2) {
                        primarySs.accept().use { s ->
                            primaryHits[0]++
                            s.getInputStream().read(ByteArray(2048))
                            val out = s.getOutputStream()
                            val body = "{\"error\":{\"code\":401,\"message\":\"unauth\",\"status\":\"UNAUTHENTICATED\"}}"
                            val resp = "HTTP/1.1 401 Unauthorized\r\nContent-Type: application/json\r\nContent-Length: " +
                                "${body.length}\r\nConnection: close\r\n\r\n$body"
                            out.write(resp.toByteArray(StandardCharsets.UTF_8))
                            out.flush()
                        }
                    }
                } catch (_: Throwable) {
                }
            }
            val tFallback = Thread {
                try {
                    fallbackSs.accept().use { s ->
                        fallbackHits[0]++
                        s.getInputStream().read(ByteArray(2048))
                        val out = s.getOutputStream()
                        val body = "{\"instances\":[{\"uuid\":\"pc-1\",\"status\":\"INSTANCE_STATUS_CONNECTED\",\"metadata\":{\"name\":\"MyPC\"}}]}"
                        val resp = "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: " +
                            "${body.length}\r\nConnection: close\r\n\r\n$body"
                        out.write(resp.toByteArray(StandardCharsets.UTF_8))
                        out.flush()
                    }
                } catch (_: Throwable) {
                }
            }
            tPrimary.start()
            tFallback.start()

            try {
                val client = RemoteRelayClient(
                    object : RemoteRelayClient.TokenSource {
                        private var gen = 0
                        override fun getAccessToken(forceRefresh: Boolean): String {
                            if (forceRefresh) gen++
                            return "tok-$gen"
                        }
                        override fun getSelfInstanceId(): String = ""
                        override fun invalidate() {}
                    },
                    arrayOf(
                        "http://127.0.0.1:${primarySs.localPort}",
                        "http://127.0.0.1:${fallbackSs.localPort}",
                    ),
                    "paragrav-test/1.0",
                )
                val res = client.listInstances()
                assertTrue("fallback listInstances ok", res.optBoolean("ok", false))
                assertEq("fallback instance count", 1, res.getJSONArray("instances").length())
                assertEq("primary hit twice (initial + refresh)", 2, primaryHits[0])
                assertEq("fallback hit once", 1, fallbackHits[0])
                val pgMeta = JSONObject().put("productName", "Paragrav Desktop")
                val agMeta = JSONObject().put("productName", "Antigravity")
                val mobMeta = JSONObject().put("productName", "Paragrav Android")
                assertTrue("accepts Paragrav Desktop instance label", RemoteRelayClient.isCompatibleDesktopInstance(JSONObject(), pgMeta))
                assertTrue("accepts upstream Antigravity Desktop instance label", RemoteRelayClient.isCompatibleDesktopInstance(JSONObject(), agMeta))
                assertTrue("rejects mobile Android peer label", !RemoteRelayClient.isCompatibleDesktopInstance(JSONObject(), mobMeta))
            } finally {
                try { primarySs.close() } catch (_: Throwable) {}
                try { fallbackSs.close() } catch (_: Throwable) {}
                tPrimary.join(2000)
                tFallback.join(2000)
            }
        }

        @Throws(Exception::class)
        private fun testOAuthClientExtractionAndDirectRefresh() {
            val fakeSecret1 = "GOCSPX" + "-0000000000000000000000000001"
            val fakeSecret2 = "GOCSPX" + "-0000000000000000000000000002"
            val packedBinary = "runtime" +
                "111111111111-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa.apps.googleusercontent.com[Auth]" +
                "222222222222-bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb.apps.googleusercontent.com" +
                fakeSecret1 + "https://cloudcode-pa.googleapis.com" +
                fakeSecret2 + "extra-trailing-chars"
            val pairs = RemoteAuthClient.extractOAuthClientPairs(
                ByteArrayInputStream(packedBinary.toByteArray(StandardCharsets.ISO_8859_1)),
            )
            assertTrue("extracted at least 2 pairs", pairs.size >= 2)
            assertEq(
                "pair 0 id",
                "111111111111-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa.apps.googleusercontent.com",
                pairs[0].clientId,
            )
            assertEq("pair 0 secret exact 35 chars", fakeSecret1, pairs[0].clientSecret)
            assertEq("pair 1 secret exact 35 chars", fakeSecret2, pairs[1].clientSecret)

            // Mock OAuth token endpoint: pair 0 -> 401 invalid_client, pair 1 -> 200 fresh token
            val ss = ServerSocket(0, 8, InetAddress.getByName("127.0.0.1"))
            val server = Thread {
                try {
                    for (i in 0 until 3) {
                        ss.accept().use { s ->
                            val input = s.getInputStream()
                            val acc = ByteArrayOutputStream()
                            val buf = ByteArray(4096)
                            var req = ""
                            while (true) {
                                val n = input.read(buf)
                                if (n <= 0) break
                                acc.write(buf, 0, n)
                                req = String(acc.toByteArray(), StandardCharsets.UTF_8)
                                val hdrEnd = req.indexOf("\r\n\r\n")
                                if (hdrEnd < 0) continue
                                var contentLength = 0
                                val headerLines = req.substring(0, hdrEnd).split("\r\n")
                                for (line in headerLines) {
                                    val colon = line.indexOf(':')
                                    if (colon > 0 && "content-length".equals(line.substring(0, colon).trim(), ignoreCase = true)) {
                                        contentLength = line.substring(colon + 1).trim().toIntOrNull() ?: 0
                                    }
                                }
                                if (acc.size() >= hdrEnd + 4 + contentLength) {
                                    break
                                }
                            }
                            val out = s.getOutputStream()
                            val (code, body) = when {
                                req.contains("rt-revoked") -> 400 to "{\"error\":\"invalid_grant\"}"
                                req.contains("111111111111-") -> 401 to "{\"error\":\"invalid_client\"}"
                                else -> 200 to "{\"access_token\":\"ya29.fresh\",\"expires_in\":3600}"
                            }
                            val resp = "HTTP/1.1 $code OK\r\nContent-Type: application/json\r\nContent-Length: " +
                                "${body.length}\r\nConnection: close\r\n\r\n$body"
                            out.write(resp.toByteArray(StandardCharsets.UTF_8))
                            out.flush()
                        }
                    }
                } catch (_: Throwable) {
                }
            }
            server.start()
            try {
                val endpoint = "http://127.0.0.1:${ss.localPort}/token"
                val before = System.currentTimeMillis()
                val res = RemoteAuthClient.refreshWithOAuthEndpoint(endpoint, "rt-valid", pairs.subList(0, 2))
                assertTrue("refresh result non-null", res != null && res.token != null)
                assertEq("fresh access token", "ya29.fresh", res!!.token!!.accessToken)
                assertEq("winning client id", pairs[1].clientId, res.winningPair!!.clientId)
                assertTrue("expiry in future", res.token.expiryMs > before + 3500_000L)

                var threwAuthReq = false
                try {
                    RemoteAuthClient.refreshWithOAuthEndpoint(endpoint, "rt-revoked", pairs.subList(0, 2))
                } catch (_: RemoteAuthClient.AuthRequiredException) {
                    threwAuthReq = true
                }
                assertTrue("invalid_grant throws AuthRequiredException", threwAuthReq)
            } finally {
                try { ss.close() } catch (_: Throwable) {}
                server.join(2000)
            }
        }

        @Throws(Exception::class)
        private fun testOAuthRefreshRotationAndTransientRetry() {
            val pairs = listOf(
                RemoteAuthClient.OAuthClientPair("pair-0-id", "pair-0-sec"),
                RemoteAuthClient.OAuthClientPair("pair-1-id", "pair-1-sec"),
            )

            // 1. Transient HTTP 503 on winning pair retries once on same pair and preserves rotated refresh_token
            val ss1 = ServerSocket(0, 8, InetAddress.getByName("127.0.0.1"))
            val hits1 = AtomicInteger(0)
            val sawPair1OnTransient = AtomicBoolean(false)
            val srv1 = Thread {
                try {
                    for (i in 0 until 2) {
                        ss1.accept().use { s ->
                            val req = readHttpRequestFully(s.getInputStream())
                            if (req.contains("pair-1-id")) {
                                sawPair1OnTransient.set(true)
                            }
                            val n = hits1.incrementAndGet()
                            val (code, body) = if (n == 1) {
                                503 to "{\"error\":\"temporarily_unavailable\"}"
                            } else {
                                200 to "{\"access_token\":\"ya29.retry-ok\",\"refresh_token\":\"rt-rotated-2\",\"expires_in\":3600}"
                            }
                            val resp = "HTTP/1.1 $code OK\r\nContent-Type: application/json\r\nContent-Length: " +
                                "${body.length}\r\nConnection: close\r\n\r\n$body"
                            s.getOutputStream().write(resp.toByteArray(StandardCharsets.UTF_8))
                            s.getOutputStream().flush()
                        }
                    }
                } catch (_: Throwable) {
                }
            }
            srv1.start()
            try {
                val res = RemoteAuthClient.refreshWithOAuthEndpoint(
                    "http://127.0.0.1:${ss1.localPort}/token",
                    "rt-initial-1",
                    pairs,
                    0L,
                )
                assertTrue("transient 503 recovered on retry", res != null && res.token != null)
                assertEq("recovered access token", "ya29.retry-ok", res!!.token!!.accessToken)
                assertEq("rotated refresh_token preserved", "rt-rotated-2", res.token.refreshToken)
                assertEq("winning pair stayed pair-0", "pair-0-id", res.winningPair!!.clientId)
                assertEq("retried exactly once (2 hits total)", 2, hits1.get())
                assertTrue("never hammered fallback pair-1 during 503", !sawPair1OnTransient.get())
            } finally {
                try { ss1.close() } catch (_: Throwable) {}
                srv1.join(2000)
            }

            // 2. Persistent HTTP 503 throws IOException (NOT AuthRequiredException) without trying mismatched pair-1
            val ss2 = ServerSocket(0, 8, InetAddress.getByName("127.0.0.1"))
            val hits2 = AtomicInteger(0)
            val sawPair1Persistent = AtomicBoolean(false)
            val srv2 = Thread {
                try {
                    for (i in 0 until 2) {
                        ss2.accept().use { s ->
                            val req = readHttpRequestFully(s.getInputStream())
                            if (req.contains("pair-1-id")) {
                                sawPair1Persistent.set(true)
                            }
                            hits2.incrementAndGet()
                            val body = "{\"error\":\"temporarily_unavailable\"}"
                            val resp = "HTTP/1.1 503 Service Unavailable\r\nContent-Type: application/json\r\nContent-Length: " +
                                "${body.length}\r\nConnection: close\r\n\r\n$body"
                            s.getOutputStream().write(resp.toByteArray(StandardCharsets.UTF_8))
                            s.getOutputStream().flush()
                        }
                    }
                } catch (_: Throwable) {
                }
            }
            srv2.start()
            try {
                var threwIo = false
                var threwAuth = false
                try {
                    RemoteAuthClient.refreshWithOAuthEndpoint(
                        "http://127.0.0.1:${ss2.localPort}/token",
                        "rt-initial-1",
                        pairs,
                        0L,
                    )
                } catch (_: RemoteAuthClient.AuthRequiredException) {
                    threwAuth = true
                } catch (_: IOException) {
                    threwIo = true
                }
                assertTrue("persistent 503 throws IOException", threwIo)
                assertTrue("persistent 503 does NOT throw AuthRequiredException", !threwAuth)
                assertEq("persistent 503 stops after 2 attempts on pair-0", 2, hits2.get())
                assertTrue("persistent 503 never iterated to pair-1", !sawPair1Persistent.get())
            } finally {
                try { ss2.close() } catch (_: Throwable) {}
                srv2.join(2000)
            }
        }

        private fun readHttpRequestFully(input: java.io.InputStream): String {
            val acc = ByteArrayOutputStream()
            val buf = ByteArray(4096)
            var req = ""
            while (true) {
                val n = input.read(buf)
                if (n <= 0) break
                acc.write(buf, 0, n)
                req = String(acc.toByteArray(), StandardCharsets.UTF_8)
                val hdrEnd = req.indexOf("\r\n\r\n")
                if (hdrEnd < 0) continue
                var contentLength = 0
                for (line in req.substring(0, hdrEnd).split("\r\n")) {
                    val colon = line.indexOf(':')
                    if (colon > 0 && "content-length".equals(line.substring(0, colon).trim(), ignoreCase = true)) {
                        contentLength = line.substring(colon + 1).trim().toIntOrNull() ?: 0
                    }
                }
                if (acc.size() >= hdrEnd + 4 + contentLength) {
                    break
                }
            }
            return req
        }

        @Throws(Exception::class)
        internal fun testRemoteRelayServerBootAuthAndHostOrigin() {
            val webDir = createTempDir("agy-relay-web-")
            val indexHtml = File(webDir, "index.html")
            Files.write(
                indexHtml.toPath(),
                "<!doctype html><html><head><title>RC</title></head><body>ok</body></html>"
                    .toByteArray(StandardCharsets.UTF_8),
            )

            val server = RemoteRelayServer(webDir, null, 0)
            server.setActiveTarget("pc-uuid-1", "MyDesktop", "sess-1", "bridge-secret-xyz", null)
            try {
                val port = server.start()
                assertTrue("relay server bound port", port > 0)
                val bootToken = server.getBootToken()
                val relayToken = server.getRelayToken()
                assertEq("bootToken 64 hex chars", 64, bootToken.length)
                assertTrue("bootToken differs from relayToken", bootToken != relayToken)

                // 1. Unauthenticated GET / returns 403 and does NOT leak relayToken or bridgeToken
                val unauthResp = sendRawHttp(
                    port,
                    "GET / HTTP/1.1\r\nHost: 127.0.0.1:$port\r\nConnection: close\r\n\r\n",
                )
                assertTrue("unauthenticated GET / returns 403", unauthResp.contains("HTTP/1.1 403 Forbidden"))
                assertTrue("unauthenticated GET / does not leak relayToken", !unauthResp.contains(relayToken))
                assertTrue("unauthenticated GET / does not leak bridgeToken", !unauthResp.contains("bridge-secret-xyz"))

                // 2. Wrong ?boot= token returns 403
                val wrongBootResp = sendRawHttp(
                    port,
                    "GET /?boot=deadbeef HTTP/1.1\r\nHost: 127.0.0.1:$port\r\nConnection: close\r\n\r\n",
                )
                assertTrue("wrong ?boot= returns 403", wrongBootResp.contains("HTTP/1.1 403 Forbidden"))
                assertTrue("wrong ?boot= does not leak relayToken", !wrongBootResp.contains(relayToken))

                // 3. Authenticated GET /?boot=<token> returns 200, injects tokens, and sets HttpOnly SameSite=Strict cookie
                val authResp = sendRawHttp(
                    port,
                    "GET /?boot=$bootToken HTTP/1.1\r\nHost: 127.0.0.1:$port\r\nConnection: close\r\n\r\n",
                )
                assertTrue("authenticated GET /?boot= returns 200", authResp.contains("HTTP/1.1 200 OK"))
                assertTrue(
                    "authenticated GET sets HttpOnly SameSite=Strict cookie",
                    authResp.contains("Set-Cookie: agy_remote_session=${server.getSessionCookieToken()}; HttpOnly; SameSite=Strict; Path=/"),
                )
                assertTrue("authenticated GET injects relayToken", authResp.contains(relayToken))
                assertTrue("authenticated GET injects bridgeToken", authResp.contains("bridge-secret-xyz"))

                // 4. Subsequent GET / with valid session cookie succeeds without ?boot=
                val cookieResp = sendRawHttp(
                    port,
                    "GET / HTTP/1.1\r\nHost: 127.0.0.1:$port\r\nCookie: agy_remote_session=${server.getSessionCookieToken()}\r\nConnection: close\r\n\r\n",
                )
                assertTrue("GET / with valid session cookie returns 200", cookieResp.contains("HTTP/1.1 200 OK"))
                assertTrue("cookie-authenticated GET injects relayToken", cookieResp.contains(relayToken))

                // 5. Non-loopback Host header rejected with 403 even with valid ?boot=
                val badHostResp = sendRawHttp(
                    port,
                    "GET /?boot=$bootToken HTTP/1.1\r\nHost: evil.example:$port\r\nConnection: close\r\n\r\n",
                )
                assertTrue("non-loopback Host rejected 403", badHostResp.contains("HTTP/1.1 403 Forbidden"))

                // 6. Foreign Origin on /_agy_relay/ws rejected with 403 even with valid relayToken
                val badWsOriginResp = sendRawHttp(
                    port,
                    "GET /_agy_relay/ws?token=$relayToken HTTP/1.1\r\n" +
                        "Host: 127.0.0.1:$port\r\n" +
                        "Origin: https://evil.example\r\n" +
                        "Upgrade: websocket\r\n" +
                        "Connection: Upgrade\r\n" +
                        "Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\n" +
                        "Sec-WebSocket-Version: 13\r\n\r\n",
                )
                assertTrue(
                    "foreign Origin on /_agy_relay/ws rejected 403",
                    badWsOriginResp.contains("HTTP/1.1 403 Forbidden"),
                )

                // 7. Same-origin loopback Origin on /_agy_relay/ws succeeds (101 Switching Protocols)
                Socket("127.0.0.1", port).use { ws ->
                    ws.soTimeout = 3000
                    val cout = ws.getOutputStream()
                    val cin = ws.getInputStream()
                    val wsReq = "GET /_agy_relay/ws?token=$relayToken HTTP/1.1\r\n" +
                        "Host: 127.0.0.1:$port\r\n" +
                        "Origin: http://127.0.0.1:$port\r\n" +
                        "Upgrade: websocket\r\n" +
                        "Connection: Upgrade\r\n" +
                        "Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\n" +
                        "Sec-WebSocket-Version: 13\r\n\r\n"
                    cout.write(wsReq.toByteArray(StandardCharsets.US_ASCII))
                    cout.flush()
                    val respHdr = ByteArrayOutputStream()
                    var p3 = 0
                    var p2 = 0
                    var p1 = 0
                    var cur: Int
                    while (cin.read().also { cur = it } != -1) {
                        respHdr.write(cur)
                        if (p3 == '\r'.code && p2 == '\n'.code && p1 == '\r'.code && cur == '\n'.code) break
                        p3 = p2
                        p2 = p1
                        p1 = cur
                    }
                    val hdrStr = String(respHdr.toByteArray(), StandardCharsets.US_ASCII)
                    assertTrue(
                        "own loopback Origin on /_agy_relay/ws returns 101",
                        hdrStr.contains("101 Switching Protocols"),
                    )
                }
            } finally {
                server.stop()
                deleteRecursive(webDir)
            }
        }

        @Throws(IOException::class)
        private fun sendRawHttp(port: Int, rawReq: String): String {
            Socket("127.0.0.1", port).use { s ->
                s.soTimeout = 3000
                val out = s.getOutputStream()
                out.write(rawReq.toByteArray(StandardCharsets.US_ASCII))
                out.flush()
                val input = s.getInputStream()
                val baos = ByteArrayOutputStream()
                val buf = ByteArray(4096)
                var n: Int
                while (input.read(buf).also { n = it } != -1) {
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
                f.listFiles()?.forEach { deleteRecursive(it) }
            }
            f.delete()
        }

        @Throws(Exception::class)
        private fun testStreamTimeoutKeepAliveAndCommittedResponseGuard() {
            // 1. Streaming read timeout must be finite (> 0) and paired with TCP keepalive socket factory
            assertTrue("STREAM_READ_TIMEOUT_MS is finite (> 0)", RemoteRelayClient.STREAM_READ_TIMEOUT_MS > 0)
            assertTrue("STREAM_READ_TIMEOUT_MS <= 5 min", RemoteRelayClient.STREAM_READ_TIMEOUT_MS <= 300_000)

            val keepAliveSet = AtomicBoolean(false)
            val fakeSock = object : Socket() {
                override fun setKeepAlive(on: Boolean) {
                    keepAliveSet.set(on)
                }
            }
            val fakeDelegate = object : SSLSocketFactory() {
                override fun getDefaultCipherSuites(): Array<String> = emptyArray()
                override fun getSupportedCipherSuites(): Array<String> = emptyArray()
                override fun createSocket(): Socket = fakeSock
                override fun createSocket(s: Socket?, h: String?, p: Int, a: Boolean): Socket = fakeSock
                override fun createSocket(h: String?, p: Int): Socket = fakeSock
                override fun createSocket(h: String?, p: Int, lh: InetAddress?, lp: Int): Socket = fakeSock
                override fun createSocket(h: InetAddress?, p: Int): Socket = fakeSock
                override fun createSocket(a: InetAddress?, p: Int, la: InetAddress?, lp: Int): Socket = fakeSock
            }
            val kaFactory = RemoteRelayClient.KeepAliveSSLSocketFactory(fakeDelegate)
            kaFactory.createSocket()
            assertTrue("RemoteRelayClient KeepAliveSSLSocketFactory enables SO_KEEPALIVE", keepAliveSet.get())

            // 2. Committed-response guard: if primary drops mid-stream AFTER flushing chunk 1,
            //    streamProxyCommand MUST NOT retry fallback or duplicate chunk 1.
            val primarySs = ServerSocket(0, 8, InetAddress.getByName("127.0.0.1"))
            val fallbackSs = ServerSocket(0, 8, InetAddress.getByName("127.0.0.1"))
            val primaryHits = AtomicInteger(0)
            val fallbackHits = AtomicInteger(0)

            val tPrimary = Thread {
                try {
                    primarySs.accept().use { s ->
                        primaryHits.incrementAndGet()
                        s.soTimeout = 3000
                        s.getInputStream().read(ByteArray(2048))
                        val out = s.getOutputStream()
                        val event = "data: {\"payload\":\"" +
                            RelayCodec.base64Encode("chunk-one".toByteArray(StandardCharsets.UTF_8)) +
                            "\",\"headers\":{\"x-seq\":\"1\"}}\n\n"
                        // Send chunked HTTP 200 with 1 SSE event, then close WITHOUT terminating 0\r\n\r\n
                        // so the HTTP client sees an IOException mid-stream after chunk 1 was delivered.
                        val wire = "HTTP/1.1 200 OK\r\n" +
                            "Content-Type: text/event-stream\r\n" +
                            "Transfer-Encoding: chunked\r\n" +
                            "Connection: close\r\n\r\n" +
                            java.lang.Integer.toHexString(event.length) + "\r\n" +
                            event + "\r\n"
                        out.write(wire.toByteArray(StandardCharsets.UTF_8))
                        out.flush()
                    }
                } catch (_: Throwable) {
                }
            }
            val tFallback = Thread {
                try {
                    fallbackSs.soTimeout = 1500
                    fallbackSs.accept().use { s ->
                        fallbackHits.incrementAndGet()
                        s.getInputStream().read(ByteArray(2048))
                        val out = s.getOutputStream()
                        val event = "data: {\"payload\":\"" +
                            RelayCodec.base64Encode("duplicate-chunk".toByteArray(StandardCharsets.UTF_8)) +
                            "\"}\n\n"
                        val wire = "HTTP/1.1 200 OK\r\nContent-Type: text/event-stream\r\n" +
                            "Content-Length: ${event.length}\r\nConnection: close\r\n\r\n$event"
                        out.write(wire.toByteArray(StandardCharsets.UTF_8))
                        out.flush()
                    }
                } catch (_: Throwable) {
                }
            }
            tPrimary.start()
            tFallback.start()

            try {
                val client = RemoteRelayClient(
                    object : RemoteRelayClient.TokenSource {
                        override fun getAccessToken(forceRefresh: Boolean): String = "tok-stream"
                        override fun getSelfInstanceId(): String = ""
                        override fun invalidate() {}
                    },
                    arrayOf(
                        "http://127.0.0.1:${primarySs.localPort}",
                        "http://127.0.0.1:${fallbackSs.localPort}",
                    ),
                    "paragrav-test/1.0",
                )

                val receivedChunks = ArrayList<String>()
                val errorStatuses = ArrayList<Int>()
                val doneCalls = AtomicInteger(0)

                client.streamProxyCommand(
                    "pc-1",
                    "/svc/Stream",
                    null,
                    ByteArray(0),
                    object : RemoteRelayClient.StreamListener {
                        override fun onChunk(payload: ByteArray, headers: Map<String, String>) {
                            receivedChunks.add(String(payload, StandardCharsets.UTF_8))
                        }

                        override fun onDone() {
                            doneCalls.incrementAndGet()
                        }

                        override fun onError(status: Int, canonicalCode: Int, errorText: String?) {
                            errorStatuses.add(status)
                        }
                    },
                    RemoteRelayClient.CancelHandle(),
                )

                assertEq("primary hit once", 1, primaryHits.get())
                assertEq("fallback NEVER retried after committed chunk", 0, fallbackHits.get())
                assertEq("exactly one chunk delivered (no duplicate)", 1, receivedChunks.size)
                assertEq("chunk payload preserved", "chunk-one", receivedChunks[0])
                assertEq("onDone not called after mid-stream drop", 0, doneCalls.get())
                assertEq("onError called once after mid-stream drop", 1, errorStatuses.size)
                assertEq("mid-stream drop reports 503", 503, errorStatuses[0])
            } finally {
                try { primarySs.close() } catch (_: Throwable) {}
                try { fallbackSs.close() } catch (_: Throwable) {}
                tPrimary.join(2000)
                tFallback.join(2000)
            }

            // 3. Pre-commit connect failure STILL falls over cleanly to fallback host
            val closedPort = ServerSocket(0, 1, InetAddress.getByName("127.0.0.1")).use { it.localPort }
            ServerSocket(0, 4, InetAddress.getByName("127.0.0.1")).use { okFallback ->
                val tOk = Thread {
                    try {
                        okFallback.accept().use { s ->
                            s.soTimeout = 3000
                            s.getInputStream().read(ByteArray(2048))
                            val out = s.getOutputStream()
                            val event = "data: {\"payload\":\"" +
                                RelayCodec.base64Encode("from-fallback".toByteArray(StandardCharsets.UTF_8)) +
                                "\"}\n\n"
                            val wire = "HTTP/1.1 200 OK\r\nContent-Type: text/event-stream\r\n" +
                                "Content-Length: ${event.length}\r\nConnection: close\r\n\r\n$event"
                            out.write(wire.toByteArray(StandardCharsets.UTF_8))
                            out.flush()
                        }
                    } catch (_: Throwable) {
                    }
                }
                tOk.start()
                val client2 = RemoteRelayClient(
                    object : RemoteRelayClient.TokenSource {
                        override fun getAccessToken(forceRefresh: Boolean): String = "tok-stream"
                        override fun getSelfInstanceId(): String = ""
                        override fun invalidate() {}
                    },
                    arrayOf(
                        "http://127.0.0.1:$closedPort",
                        "http://127.0.0.1:${okFallback.localPort}",
                    ),
                    "paragrav-test/1.0",
                )
                val chunks2 = ArrayList<String>()
                val done2 = AtomicInteger(0)
                client2.streamProxyCommand(
                    "pc-1",
                    "/svc/Stream",
                    null,
                    ByteArray(0),
                    object : RemoteRelayClient.StreamListener {
                        override fun onChunk(payload: ByteArray, headers: Map<String, String>) {
                            chunks2.add(String(payload, StandardCharsets.UTF_8))
                        }
                        override fun onDone() {
                            done2.incrementAndGet()
                        }
                        override fun onError(status: Int, canonicalCode: Int, errorText: String?) {
                            throw AssertionError("unexpected error: $status $errorText")
                        }
                    },
                    RemoteRelayClient.CancelHandle(),
                )
                tOk.join(2000)
                assertEq("pre-commit failover delivers fallback chunk", 1, chunks2.size)
                assertEq("pre-commit failover payload", "from-fallback", chunks2[0])
                assertEq("pre-commit failover completes cleanly", 1, done2.get())
            }
        }

        @Throws(Exception::class)
        private fun testRemoteRelayServerFullWebIndexAssetsAndStreamUpstreamError() {
            // 1. Path safety & local asset tag versioning helpers
            assertTrue("valid nested asset path", RemoteRelayServer.isSafeRelativeAssetPath("generated/patches/ambient_theme.js"))
            assertTrue("rejects parent traversal", !RemoteRelayServer.isSafeRelativeAssetPath("../secret.txt"))
            assertTrue("rejects backslash traversal", !RemoteRelayServer.isSafeRelativeAssetPath("generated\\main.js"))
            assertTrue("rejects leading slash", !RemoteRelayServer.isSafeRelativeAssetPath("/generated/main.js"))
            assertTrue("rejects NUL byte", !RemoteRelayServer.isSafeRelativeAssetPath("generated/main.js\u0000.png"))

            val sampleHtml = "<head><link rel=\"stylesheet\" href=\"./compiled_tailwind.css\">" +
                "<script src=\"./generated/patches/ambient_theme.js\"></script>" +
                "<script src=\"./generated/patches/app_updates.js\"></script></head>"
            val versioned = RemoteRelayServer.appendVersionToLocalAssetTags(sampleHtml, "ab12cd34")
            assertTrue("versions css link", versioned.contains("./compiled_tailwind.css?v=ab12cd34"))
            assertTrue("versions ambient_theme.js", versioned.contains("./generated/patches/ambient_theme.js?v=ab12cd34"))
            assertTrue("versions app_updates.js", versioned.contains("./generated/patches/app_updates.js?v=ab12cd34"))

            // 2. Serve real repo web/index.html (if generated/ exists) or a full synthetic mirror of web/index.html
            //    and prove EVERY <script src="..."> and <link href="..."> resolves 200 OK with query params stripped.
            val candidateDirs = arrayOf(File("web"), File("../web"))
            var realWebDir: File? = null
            for (cand in candidateDirs) {
                if (File(cand, "index.html").isFile && File(cand, "generated/patches/remote_desktop.js").isFile) {
                    realWebDir = cand
                    break
                }
            }

            var tempWebDir: File? = null
            val activeWebDir = if (realWebDir != null) {
                realWebDir
            } else {
                tempWebDir = createTempDir("agy-relay-full-web-")
                val realIdx = candidateDirs.map { File(it, "index.html") }.firstOrNull { it.isFile }
                val idxBytes = realIdx?.readBytes()
                    ?: (
                        "<!doctype html><html><head>" +
                            "<link rel=\"stylesheet\" href=\"./compiled_tailwind.css\" />" +
                            "<link rel=\"stylesheet\" href=\"./jetbox.css\" />" +
                            "<script src=\"./generated/bridge.core.js\"></script>" +
                            "<script src=\"./generated/boot/theme-bootstrap.js\"></script>" +
                            "</head><body><div id=\"root\"></div>" +
                            "<script src=\"./prism_bundle.js\"></script>" +
                            "<script type=\"module\" src=\"./generated/main.js\"></script>" +
                            "<script src=\"./generated/patches/gemini_ui.js\"></script>" +
                            "<script src=\"./generated/patches/ambient_theme.js\"></script>" +
                            "<script src=\"./generated/patches/web_optimizations.js\"></script>" +
                            "<script src=\"./generated/patches/ai_models_menu.js\"></script>" +
                            "<script src=\"./generated/patches/app_updates.js\"></script>" +
                            "<script src=\"./generated/patches/agent_notifications.js\"></script>" +
                            "<script src=\"./generated/patches/remote_desktop.js\"></script>" +
                            "</body></html>"
                        ).toByteArray(StandardCharsets.UTF_8)
                Files.write(File(tempWebDir, "index.html").toPath(), idxBytes)
                val tagRe = java.util.regex.Pattern.compile("(?:src|href)\\s*=\\s*[\"']\\./([^\"'?]+)[\"']")
                val m = tagRe.matcher(String(idxBytes, StandardCharsets.UTF_8))
                while (m.find()) {
                    val rel = m.group(1) ?: continue
                    val f = File(tempWebDir, rel)
                    f.parentFile?.mkdirs()
                    Files.write(f.toPath(), "/* stub $rel */".toByteArray(StandardCharsets.UTF_8))
                }
                tempWebDir
            }

            val server = RemoteRelayServer(activeWebDir, null, 0)
            server.setActiveTarget("pc-e2e-1", "DesktopE2E", "sess-e2e-1", "bridge-secret-e2e", null)
            try {
                val port = server.start()
                val bootToken = server.getBootToken()
                val htmlResp = sendRawHttp(
                    port,
                    "GET /?boot=$bootToken HTTP/1.1\r\nHost: 127.0.0.1:$port\r\nConnection: close\r\n\r\n",
                )
                assertTrue("boot GET / returns 200 OK", htmlResp.startsWith("HTTP/1.1 200 OK"))
                val cookieVal = server.getSessionCookieToken()

                val assetMatcher = java.util.regex.Pattern.compile(
                    "<(?:script|link)\\b[^>]*?\\b(?:src|href)\\s*=\\s*[\"'](\\./[^\"']+)[\"']",
                    java.util.regex.Pattern.CASE_INSENSITIVE,
                ).matcher(htmlResp)

                var checkedAssets = 0
                while (assetMatcher.find()) {
                    val rawRef = assetMatcher.group(1) ?: continue
                    assertTrue("asset tag carries ?v= version param ($rawRef)", rawRef.contains("?v="))
                    val reqPath = "/" + rawRef.removePrefix("./")
                    // Use HEAD for multi-MB main.js and GET for all other bundles to verify both paths cleanly.
                    val method = if (reqPath.startsWith("/generated/main.js")) "HEAD" else "GET"
                    val assetResp = sendRawHttp(
                        port,
                        "$method $reqPath HTTP/1.1\r\nHost: 127.0.0.1:$port\r\nCookie: agy_remote_session=$cookieVal\r\nConnection: close\r\n\r\n",
                    )
                    assertTrue("$method $reqPath resolves 200 OK", assetResp.startsWith("HTTP/1.1 200 OK"))
                    assertTrue("$method $reqPath has non-zero Content-Length", !assetResp.contains("Content-Length: 0\r\n"))
                    checkedAssets++
                }
                assertTrue("verified all >= 12 Remote HTML script/link tags (got $checkedAssets)", checkedAssets >= 12)
            } finally {
                server.stop()
                deleteRecursive(tempWebDir)
            }

            // 3. RemoteRelayClient.streamProxyCommand reports upstream x-http-status error via onError (NOT onChunk + onDone)
            ServerSocket(0, 4, InetAddress.getByName("127.0.0.1")).use { errSs ->
                val tErr = Thread {
                    try {
                        errSs.accept().use { s ->
                            s.soTimeout = 3000
                            s.getInputStream().read(ByteArray(2048))
                            val errPayload = "{\"code\":\"unimplemented\",\"message\":\"JetboxSubscribeToState not implemented\"}"
                                .toByteArray(StandardCharsets.UTF_8)
                            val event = "data: {\"payload\":\"" +
                                RelayCodec.base64Encode(errPayload) +
                                "\",\"headers\":{\"x-http-status\":\"501\",\"content-type\":\"application/json\"}}\n\n"
                            val wire = "HTTP/1.1 200 OK\r\nContent-Type: text/event-stream\r\n" +
                                "Content-Length: ${event.length}\r\nConnection: close\r\n\r\n$event"
                            s.getOutputStream().write(wire.toByteArray(StandardCharsets.UTF_8))
                            s.getOutputStream().flush()
                        }
                    } catch (_: Throwable) {
                    }
                }
                tErr.start()

                val client = RemoteRelayClient(
                    object : RemoteRelayClient.TokenSource {
                        override fun getAccessToken(forceRefresh: Boolean): String = "tok-err-stream"
                        override fun getSelfInstanceId(): String = ""
                        override fun invalidate() {}
                    },
                    arrayOf("http://127.0.0.1:${errSs.localPort}"),
                    "paragrav-test/1.0",
                )
                val chunkCalls = AtomicInteger(0)
                val doneCalls = AtomicInteger(0)
                val gotStatus = AtomicInteger(0)
                val gotCanonical = AtomicInteger(0)

                client.streamProxyCommand(
                    "pc-1",
                    "/exa.language_server_pb.LanguageServerService/JetboxSubscribeToState",
                    null,
                    ByteArray(5),
                    object : RemoteRelayClient.StreamListener {
                        override fun onChunk(payload: ByteArray, headers: Map<String, String>) {
                            chunkCalls.incrementAndGet()
                        }
                        override fun onDone() {
                            doneCalls.incrementAndGet()
                        }
                        override fun onError(status: Int, canonicalCode: Int, errorText: String?) {
                            gotStatus.set(status)
                            gotCanonical.set(canonicalCode)
                        }
                    },
                    RemoteRelayClient.CancelHandle(),
                )
                tErr.join(2000)
                assertEq("upstream error stream never emits bogus chunk", 0, chunkCalls.get())
                assertEq("upstream error stream never emits onDone", 0, doneCalls.get())
                assertEq("upstream error stream reports HTTP 501", 501, gotStatus.get())
                assertEq("upstream error stream maps canonical UNIMPLEMENTED (12)", 12, gotCanonical.get())
            }
        }
    }
}

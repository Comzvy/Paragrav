package com.paragrav

import com.paragrav.ai.AiProfileHealth
import com.paragrav.ai.CloudCodeHybridProxy
import com.paragrav.ai.GeminiWireTranslator
import com.paragrav.ai.local.LocalLlmManager
import com.paragrav.ai.local.LocalModelStore
import com.paragrav.browser.CdpWsInterceptor
import com.paragrav.core.CoreLauncher
import com.paragrav.core.CoreProcessSupervisor
import com.paragrav.install.TarExtractor
import com.paragrav.oauth.GoogleAccountPool
import com.paragrav.oauth.OAuthConstants
import com.paragrav.oauth.OAuthTokenStore
import com.paragrav.remote.RelayWebSocket
import com.paragrav.remote.RemoteRelayServer
import com.paragrav.theme.ThemeColors
import com.paragrav.theme.ThemeController
import com.paragrav.ui.KeepScreenOnPrefs
import com.paragrav.ui.splash.LogExporter
import com.paragrav.ui.touch.TouchHapticsPrefs
import org.json.JSONArray
import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.BufferedReader
import java.io.ByteArrayInputStream
import java.io.ByteArrayOutputStream
import java.io.File
import java.io.IOException
import java.io.InputStreamReader
import java.io.PipedInputStream
import java.io.PipedOutputStream
import java.net.InetAddress
import java.net.ServerSocket
import java.nio.charset.StandardCharsets
import java.nio.file.Files
import java.util.concurrent.CountDownLatch
import java.util.concurrent.Executors
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicInteger

/**
 * Pure-JVM regression tests covering critical stability, security, concurrency,
 * protocol, and UI/UX fixes from the exhaustive Paragrav Android audit.
 */
class AuditHardeningTest {

    @Test
    fun testThemeControllerPreservesExplicitThemePin() {
        // Explicit dark pin while OS is dark must stay MODE_DARK (not revert to MODE_SYSTEM).
        assertEquals(
            ThemeColors.MODE_DARK,
            ThemeController.reconcileVisualThemeMode(
                currentMode = ThemeColors.MODE_DARK,
                currentIsDark = true,
                visualDark = true,
                systemDark = true,
            ),
        )
        // Explicit light pin while OS is light must stay MODE_LIGHT.
        assertEquals(
            ThemeColors.MODE_LIGHT,
            ThemeController.reconcileVisualThemeMode(
                currentMode = ThemeColors.MODE_LIGHT,
                currentIsDark = false,
                visualDark = false,
                systemDark = false,
            ),
        )
        // Genuine visual divergence (pinned light -> UI switches to dark matching OS dark) reconciles to MODE_SYSTEM.
        assertEquals(
            ThemeColors.MODE_SYSTEM,
            ThemeController.reconcileVisualThemeMode(
                currentMode = ThemeColors.MODE_LIGHT,
                currentIsDark = false,
                visualDark = true,
                systemDark = true,
            ),
        )
        // Genuine visual divergence (system/light -> UI switches to dark while OS is light) reconciles to MODE_DARK.
        assertEquals(
            ThemeColors.MODE_DARK,
            ThemeController.reconcileVisualThemeMode(
                currentMode = ThemeColors.MODE_SYSTEM,
                currentIsDark = false,
                visualDark = true,
                systemDark = false,
            ),
        )
    }

    @Test
    fun testRelayWebSocketMidFragmentControlFrame() {
        val wire = ByteArrayOutputStream()
        // Fragment 1: FIN=0, OP_TEXT, "hel"
        writeUnmaskedWsFrame(wire, fin = false, opcode = RelayWebSocket.OP_TEXT, payload = "hel".toByteArray(StandardCharsets.UTF_8))
        // Interleaved control frame: FIN=1, OP_PING, "ping"
        writeUnmaskedWsFrame(wire, fin = true, opcode = RelayWebSocket.OP_PING, payload = "ping".toByteArray(StandardCharsets.UTF_8))
        // Fragment 2: FIN=1, OP_CONT (0), "lo"
        writeUnmaskedWsFrame(wire, fin = true, opcode = 0x0, payload = "lo".toByteArray(StandardCharsets.UTF_8))

        val reader = RelayWebSocket.FrameReader(ByteArrayInputStream(wire.toByteArray()))
        val f1 = reader.readFrame()
        assertNotNull(f1)
        assertEquals(RelayWebSocket.OP_PING, f1!!.opcode)
        assertEquals("ping", f1.text())

        val f2 = reader.readFrame()
        assertNotNull(f2)
        assertEquals(RelayWebSocket.OP_TEXT, f2!!.opcode)
        assertEquals("hello", f2.text())
    }

    @Test
    fun testPrefsNullContextDefaultsAndBoundedLogShare() {
        assertFalse(KeepScreenOnPrefs.isEnabled(null))
        assertTrue(TouchHapticsPrefs.isEnabled(null))

        val hugeReport = "A".repeat(200_000)
        val bounded = LogExporter.buildShareText(hugeReport, "/tmp/log.txt")
        assertTrue("bounded below 64 KiB", bounded.length <= 64 * 1024)
        assertTrue("includes saved path footer", bounded.contains("/tmp/log.txt"))

        val emptyShare = LogExporter.buildShareText("", null)
        assertTrue("empty report produces readable text", emptyShare.isNotBlank())
    }

    @Test
    fun testCoreLauncherIsCoreCmdlineMatchesArgv0AndLinkerOnly() {
        fun bytes(s: String): ByteArray = s.toByteArray(StandardCharsets.UTF_8)

        val direct = bytes("/data/user/0/com.paragrav/files/core/language_server_linux_arm\u0000--port=8080\u0000")
        assertTrue(CoreLauncher.isCoreCmdline(direct, direct.size))

        val linker = bytes("/system/bin/linker64\u0000/data/user/0/com.paragrav/files/core/language_server_linux_arm\u0000--port=8080\u0000")
        assertTrue(CoreLauncher.isCoreCmdline(linker, linker.size))

        val grepCmd = bytes("/bin/grep\u0000language_server_linux_arm\u0000/proc/1/cmdline\u0000")
        assertFalse("must NOT match grep argv[1]", CoreLauncher.isCoreCmdline(grepCmd, grepCmd.size))

        val shCmd = bytes("/system/bin/sh\u0000-c\u0000echo language_server_linux_arm\u0000")
        assertFalse("must NOT match shell argument substring", CoreLauncher.isCoreCmdline(shCmd, shCmd.size))

        assertFalse(CoreLauncher.isCoreCmdline(ByteArray(0), 0))
    }

    @Test
    fun testTarExtractorRejectsTermuxPrefixTraversalAndLongNamePrefix() {
        val root = Files.createTempDirectory("agy-tar-test-").toFile()
        try {
            // 1. GNU LongName ('L') with a stale USTAR dirPrefix must NOT double-prefix the path.
            val longFileName = "sub/" + "a".repeat(110) + ".txt"
            val tarBytes = ByteArrayOutputStream()
            writeTarEntry(tarBytes, "././@LongLink", 'L'.code, (longFileName + "\u0000").toByteArray(StandardCharsets.UTF_8))
            writeTarEntry(
                tarBytes,
                name = "truncated.txt",
                type = '0'.code,
                data = "ok".toByteArray(StandardCharsets.UTF_8),
                dirPrefix = "stale_prefix",
            )
            tarBytes.write(ByteArray(1024)) // EOF zero blocks

            val dest1 = File(root, "out1")
            dest1.mkdirs()
            TarExtractor.untar(ByteArrayInputStream(tarBytes.toByteArray()), dest1)
            val expectedFile = File(dest1, longFileName)
            assertTrue("long name extracted without stale dirPrefix", expectedFile.isFile)
            assertFalse("stale prefix dir not created", File(dest1, "stale_prefix").exists())

            // 2. Symlink targeting /data/data/com.termux/files/usr/../../etc/passwd must be rejected.
            val evilTar = ByteArrayOutputStream()
            writeTarEntry(
                evilTar,
                name = "bin/escape",
                type = '2'.code,
                data = ByteArray(0),
                linkName = "/data/data/com.termux/files/usr/../../etc/passwd",
            )
            evilTar.write(ByteArray(1024))
            val dest2 = File(root, "out2")
            dest2.mkdirs()
            var rejected = false
            try {
                TarExtractor.untar(ByteArrayInputStream(evilTar.toByteArray()), dest2)
            } catch (_: IOException) {
                rejected = true
            }
            assertTrue("traversal through Termux prefix symlink rejected", rejected)
        } finally {
            root.deleteRecursively()
        }
    }

    @Test
    fun testLocalLlmManagerThreadLocalInFlightLease() {
        LocalLlmManager.beginRequest()
        try {
            assertEquals(
                "calling thread's own lease must not count as other-in-flight",
                0,
                LocalLlmManager.getOtherInFlightRequestCount(),
            )
            val otherEntered = CountDownLatch(1)
            val releaseOther = CountDownLatch(1)
            val seenFromMain = AtomicInteger(-1)
            val worker = Thread {
                LocalLlmManager.beginRequest()
                try {
                    otherEntered.countDown()
                    releaseOther.await(5, TimeUnit.SECONDS)
                } finally {
                    LocalLlmManager.endRequest()
                }
            }
            worker.start()
            assertTrue(otherEntered.await(5, TimeUnit.SECONDS))
            seenFromMain.set(LocalLlmManager.getOtherInFlightRequestCount())
            releaseOther.countDown()
            worker.join(5_000L)
            assertEquals("other thread's lease must be counted", 1, seenFromMain.get())
            assertEquals("returns to 0 once other thread finishes", 0, LocalLlmManager.getOtherInFlightRequestCount())
        } finally {
            LocalLlmManager.endRequest()
        }
    }

    @Test
    fun testCloudCodeHybridProxyPlaceholderBoundsAndNullProjectId() {
        assertEquals(1500, CloudCodeHybridProxy.parsePlaceholderSlot("MODEL_PLACEHOLDER_M1500"))
        assertEquals(1650, CloudCodeHybridProxy.parsePlaceholderSlot("MODEL_PLACEHOLDER_M1650"))
        assertEquals(-1, CloudCodeHybridProxy.parsePlaceholderSlot("MODEL_PLACEHOLDER_M1700"))
        assertEquals(-1, CloudCodeHybridProxy.parsePlaceholderSlot("MODEL_PLACEHOLDER_M9999"))

        val nullProject = JSONObject("""{"cloudaicompanionProject":null}""")
        assertEquals("", CloudCodeHybridProxy.extractProjectIdFromLoadCodeAssist(nullProject))
        val validProject = JSONObject("""{"cloudaicompanionProject":"proj-123"}""")
        assertEquals("proj-123", CloudCodeHybridProxy.extractProjectIdFromLoadCodeAssist(validProject))
    }

    @Test
    fun testGeminiWireTranslatorAnthropicSplitAndLocalToolReorder() {
        // 1. Mixed model turn with functionCall + functionResponse splits into assistant(tool_use) -> user(tool_result),
        //    and JSON null temperature/topP does not crash or emit NaN.
        val req = JSONObject().apply {
            put("generationConfig", JSONObject().apply {
                put("temperature", JSONObject.NULL)
                put("topP", 0.9)
                put("maxOutputTokens", 1024)
            })
            put("contents", JSONArray().apply {
                put(JSONObject().put("role", "user").put("parts", JSONArray().put(JSONObject().put("text", "hi"))))
                put(JSONObject().put("role", "model").put("parts", JSONArray().apply {
                    put(JSONObject().put("functionCall", JSONObject().put("name", "read_file").put("args", JSONObject().put("p", "a"))))
                    put(JSONObject().put("functionCall", JSONObject().put("name", "read_file").put("args", JSONObject().put("p", "b"))))
                    put(JSONObject().put("functionResponse", JSONObject().put("name", "read_file").put("response", JSONObject().put("out", "1"))))
                    put(JSONObject().put("functionResponse", JSONObject().put("name", "read_file").put("response", JSONObject().put("out", "2"))))
                }))
            })
        }
        val anth = GeminiWireTranslator.geminiToAnthropicRequest(req, "claude-sonnet-4-5", null, false, "")
        assertFalse("null temperature omitted", anth.has("temperature"))
        assertEquals(0.9, anth.getDouble("top_p"), 0.0001)

        val msgs = anth.getJSONArray("messages")
        assertEquals(3, msgs.length())
        assertEquals("user", msgs.getJSONObject(0).getString("role"))
        assertEquals("assistant", msgs.getJSONObject(1).getString("role"))
        assertEquals("user", msgs.getJSONObject(2).getString("role"))

        val asstBlocks = msgs.getJSONObject(1).getJSONArray("content")
        assertEquals(2, asstBlocks.length())
        val id1 = asstBlocks.getJSONObject(0).getString("id")
        val id2 = asstBlocks.getJSONObject(1).getString("id")
        assertTrue("duplicate tool calls get distinct IDs", id1 != id2)

        val resBlocks = msgs.getJSONObject(2).getJSONArray("content")
        assertEquals(2, resBlocks.length())
        assertEquals("FIFO first tool_result matches first tool_use id", id1, resBlocks.getJSONObject(0).getString("tool_use_id"))
        assertEquals("FIFO second tool_result matches second tool_use id", id2, resBlocks.getJSONObject(1).getString("tool_use_id"))

        // 2. compactOpenAiRequestForLocal reorders [forced, prioritized, others] even when <= maxTools
        val oaiReq = JSONObject().apply {
            put("messages", JSONArray().put(JSONObject().put("role", "user").put("content", "test")))
            put("tool_choice", JSONObject().put("type", "function").put("function", JSONObject().put("name", "zeta_tool")))
            put("tools", JSONArray().apply {
                put(JSONObject().put("type", "function").put("function", JSONObject().put("name", "random_tool").put("parameters", JSONObject())))
                put(JSONObject().put("type", "function").put("function", JSONObject().put("name", "run_command").put("parameters", JSONObject())))
                put(JSONObject().put("type", "function").put("function", JSONObject().put("name", "zeta_tool").put("parameters", JSONObject())))
            })
        }
        GeminiWireTranslator.compactOpenAiRequestForLocal(oaiReq, 24, 8192)
        val reordered = oaiReq.getJSONArray("tools")
        assertEquals("forced tool placed first", "zeta_tool", reordered.getJSONObject(0).getJSONObject("function").getString("name"))
        assertEquals("prioritized tool placed second", "run_command", reordered.getJSONObject(1).getJSONObject("function").getString("name"))
    }

    @Test
    fun testAiProfileHealthScansAllIsoTimestamps() {
        val now = 1_767_225_600_000L // 2026-01-01T00:00:00Z
        val body = "[2020-01-01T00:00:00Z] upstream rate limit exceeded; quota resets at 2026-01-01T00:10:00Z"
        val ms = AiProfileHealth.parseResetDurationMs(null, body, now)
        assertEquals(600_000L, ms)
    }

    @Test
    fun testGoogleAccountPoolRefreshTokenDedupAndStrictTokenStore() {
        val state = GoogleAccountPool.PoolState()
        val t1 = """{"token":{"access_token":"ya29.first","refresh_token":"1//same-refresh"}}"""
        val t2 = """{"token":{"access_token":"ya29.rotated","refresh_token":"1//same-refresh"}}"""
        val a1 = GoogleAccountPool.upsertToken(state, t1, "", 1000L, true)
        val a2 = GoogleAccountPool.upsertToken(state, t2, "", 2000L, true)
        assertNotNull(a1)
        assertNotNull(a2)
        assertEquals("refresh_token dedup prevents duplicate accounts", 1, state.accounts.size)
        assertEquals("stable id across access_token rotation", a1!!.id, a2!!.id)

        val root = Files.createTempDirectory("agy-oauth-strict-").toFile()
        try {
            val geminiDir = File(root, OAuthConstants.TOKEN_DIR).apply { mkdirs() }
            val unified = File(geminiDir, OAuthConstants.TOKEN_NAME_UNIFIED)
            val session = File(geminiDir, OAuthConstants.TOKEN_NAME_UNIFIED_SESSION)
            session.writeText("")

            for (bad in listOf("{}", """{"token":{}}""", """{"token":null}""", "not json at all")) {
                unified.writeText(bad)
                assertFalse("reject invalid token payload: $bad", OAuthTokenStore.hasTokenInFilesDir(root))
            }
            unified.writeText(t1)
            assertTrue("accept valid token JSON", OAuthTokenStore.hasTokenInFilesDir(root))
        } finally {
            root.deleteRecursively()
        }
    }

    @Test
    fun testCdpWsInterceptorPageGuardrailsBlockVaultAndDisallowedSchemes() {
        val clientOut = ByteArrayOutputStream()
        val upstreamOut = ByteArrayOutputStream()
        val clientPipeOut = PipedOutputStream()
        val clientPipeIn = PipedInputStream(clientPipeOut)
        val upstreamPipeOut = PipedOutputStream()
        val upstreamPipeIn = PipedInputStream(upstreamPipeOut)
        val exec = Executors.newSingleThreadExecutor()
        try {
            val bridgeThread = Thread {
                try {
                    CdpWsInterceptor.bridgePageWebSocket(
                        clientPipeIn,
                        clientOut,
                        upstreamPipeIn,
                        upstreamOut,
                        "https://vault.bitwarden.com/#/vault",
                        exec,
                    )
                } catch (_: Throwable) {
                }
            }
            bridgeThread.start()

            // 1. Page.navigate to file:///etc/passwd must be blocked locally without forwarding upstream
            RelayWebSocket.writeMaskedFrame(
                clientPipeOut,
                RelayWebSocket.OP_TEXT,
                """{"id":1,"method":"Page.navigate","params":{"url":"file:///etc/passwd"}}""".toByteArray(StandardCharsets.UTF_8),
            )
            // 2. Runtime.evaluate on password vault origin must be blocked locally
            RelayWebSocket.writeMaskedFrame(
                clientPipeOut,
                RelayWebSocket.OP_TEXT,
                """{"id":2,"method":"Runtime.evaluate","params":{"expression":"document.cookie"}}""".toByteArray(StandardCharsets.UTF_8),
            )
            RelayWebSocket.writeMaskedFrame(clientPipeOut, RelayWebSocket.OP_CLOSE, ByteArray(0))
            clientPipeOut.flush()
            bridgeThread.join(3_000L)
            clientPipeOut.close()
            upstreamPipeOut.close()

            val upReader = RelayWebSocket.FrameReader(ByteArrayInputStream(upstreamOut.toByteArray()))
            while (true) {
                val upFrame = upReader.readFrame() ?: break
                assertTrue(
                    "blocked page commands must not reach upstream as OP_TEXT (got opcode=${upFrame.opcode})",
                    upFrame.opcode != RelayWebSocket.OP_TEXT,
                )
            }

            val respReader = RelayWebSocket.FrameReader(ByteArrayInputStream(clientOut.toByteArray()))
            val r1 = JSONObject(respReader.readFrame()!!.text())
            assertEquals(1, r1.getInt("id"))
            assertTrue("file:// navigate returns CDP error", r1.has("error"))

            val r2 = JSONObject(respReader.readFrame()!!.text())
            assertEquals(2, r2.getInt("id"))
            assertTrue("password-vault eval returns CDP error", r2.has("error"))
        } finally {
            exec.shutdownNow()
        }
    }

    @Test
    fun testRemoteRelayServerPermanentStopPreventsRestart() {
        val srv = RemoteRelayServer(null, null, 0)
        val port = srv.start()
        assertTrue(port > 0)
        srv.stop()
        var threw = false
        try {
            srv.start()
        } catch (_: IOException) {
            threw = true
        }
        assertTrue("start() after stop() must throw IOException", threw)
    }

    @Test
    fun testCoreProcessSupervisorRedactsLogTailLines() {
        val root = Files.createTempDirectory("agy-sup-log-").toFile()
        try {
            val logsDir = File(root, "logs").apply { mkdirs() }
            File(logsDir, "core.log").writeText(
                "info startup ok\n" +
                    "error auth failed Authorization: Bearer ya29.supersecret_token_value\n" +
                    "fatal api_key=sk-ant-api03-secretvalue1234567890\n",
                StandardCharsets.UTF_8,
            )
            val tail = CoreProcessSupervisor.getLastLinesFromLog(root, 15)
            assertFalse("Bearer token must be redacted in crash tail", tail.contains("ya29.supersecret_token_value"))
            assertFalse("API key must be redacted in crash tail", tail.contains("sk-ant-api03-secretvalue1234567890"))
            assertTrue("non-secret context preserved", tail.contains("info startup ok"))
        } finally {
            root.deleteRecursively()
        }
    }

    @Test
    fun testLocalModelStoreRestartsCleanlyOnHttp206EtagMismatch() {
        val dir = Files.createTempDirectory("agy-etag-resume-").toFile()
        try {
            val newBlob = "GGUF\u0003\u0000\u0000\u0000fresh-blob-v2-bytes".toByteArray(StandardCharsets.UTF_8)
            val reqCount = AtomicInteger(0)
            ServerSocket(0, 4, InetAddress.getByName("127.0.0.1")).use { server ->
                val port = server.localPort
                val srvThread = Thread {
                    try {
                        for (attempt in 0 until 2) {
                            server.accept().use { sock ->
                                val br = BufferedReader(InputStreamReader(sock.getInputStream(), StandardCharsets.UTF_8))
                                var sawRange = false
                                while (true) {
                                    val line = br.readLine()
                                    if (line.isNullOrEmpty()) break
                                    if (line.startsWith("Range:", ignoreCase = true)) {
                                        sawRange = true
                                    }
                                }
                                reqCount.incrementAndGet()
                                val out = sock.getOutputStream()
                                if (attempt == 0 && sawRange) {
                                    // Simulate broken server ignoring If-Range and returning 206 with a NEW ETag
                                    val slice = newBlob.copyOfRange(8, newBlob.size)
                                    val hdr = "HTTP/1.1 206 Partial Content\r\n" +
                                        "ETag: \"etag-v2\"\r\n" +
                                        "Content-Range: bytes 8-${newBlob.size - 1}/${newBlob.size}\r\n" +
                                        "Content-Length: ${slice.size}\r\n" +
                                        "Connection: close\r\n\r\n"
                                    out.write(hdr.toByteArray(StandardCharsets.UTF_8))
                                    out.write(slice)
                                } else {
                                    // Retry from offset 0 returns full v2 blob
                                    val hdr = "HTTP/1.1 200 OK\r\n" +
                                        "ETag: \"etag-v2\"\r\n" +
                                        "Content-Length: ${newBlob.size}\r\n" +
                                        "Connection: close\r\n\r\n"
                                    out.write(hdr.toByteArray(StandardCharsets.UTF_8))
                                    out.write(newBlob)
                                }
                                out.flush()
                            }
                        }
                    } catch (_: IOException) {
                    }
                }.apply {
                    isDaemon = true
                    start()
                }

                val target = File(dir, "model.gguf")
                val part = File(target.absolutePath + ".part")
                val etag = File(target.absolutePath + ".etag")
                part.writeBytes("OLD_CORR".toByteArray(StandardCharsets.UTF_8))
                etag.writeText("\"etag-v1\"", StandardCharsets.UTF_8)

                val size = LocalModelStore.downloadToFile(
                    "http://127.0.0.1:$port/model.gguf",
                    target,
                    null,
                    AtomicBoolean(false),
                    LocalModelStore.RedirectValidator { url -> url.startsWith("http://127.0.0.1:") },
                    null,
                )
                srvThread.join(3_000L)

                assertEquals("should retry from 0 after 206 ETag mismatch", 2, reqCount.get())
                assertEquals(newBlob.size.toLong(), size)
                assertTrue("final file contains exact v2 bytes without stale prefix", target.readBytes().contentEquals(newBlob))
            }
        } finally {
            dir.deleteRecursively()
        }
    }

    private fun writeUnmaskedWsFrame(out: ByteArrayOutputStream, fin: Boolean, opcode: Int, payload: ByteArray) {
        out.write((if (fin) 0x80 else 0x00) or (opcode and 0x0F))
        out.write(payload.size and 0x7F)
        out.write(payload)
    }

    private fun writeTarEntry(
        out: ByteArrayOutputStream,
        name: String,
        type: Int,
        data: ByteArray,
        linkName: String = "",
        dirPrefix: String = "",
    ) {
        val hdr = ByteArray(512)
        putAscii(hdr, 0, 100, name)
        putAscii(hdr, 100, 8, "0000644\u0000")
        putAscii(hdr, 108, 8, "0000000\u0000")
        putAscii(hdr, 116, 8, "0000000\u0000")
        putAscii(hdr, 124, 12, String.format("%011o\u0000", data.size))
        putAscii(hdr, 136, 12, "00000000000\u0000")
        for (i in 148 until 156) hdr[i] = ' '.code.toByte()
        hdr[156] = type.toByte()
        putAscii(hdr, 157, 100, linkName)
        putAscii(hdr, 257, 6, "ustar\u0000")
        putAscii(hdr, 263, 2, "00")
        putAscii(hdr, 345, 155, dirPrefix)
        var sum = 0
        for (b in hdr) sum += (b.toInt() and 0xFF)
        putAscii(hdr, 148, 8, String.format("%06o\u0000 ", sum))
        out.write(hdr)
        if (data.isNotEmpty()) {
            out.write(data)
            val rem = data.size % 512
            if (rem != 0) {
                out.write(ByteArray(512 - rem))
            }
        }
    }

    private fun putAscii(buf: ByteArray, offset: Int, maxLen: Int, value: String) {
        val b = value.toByteArray(StandardCharsets.UTF_8)
        val n = minOf(b.size, maxLen)
        System.arraycopy(b, 0, buf, offset, n)
    }
}

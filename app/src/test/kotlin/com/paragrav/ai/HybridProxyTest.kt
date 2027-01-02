package com.paragrav.ai

import android.content.Context
import android.os.ParcelFileDescriptor
import android.system.Os
import com.paragrav.core.CoreRuntimeState
import com.paragrav.gateway.SystemGatewayServer
import com.paragrav.net.TcpKeepAlive
import com.paragrav.runtime.CoreInstaller
import org.json.JSONArray
import org.json.JSONObject
import org.junit.Test
import java.io.BufferedInputStream
import java.io.ByteArrayInputStream
import java.io.ByteArrayOutputStream
import java.io.EOFException
import java.io.File
import java.io.FileDescriptor
import java.io.FileInputStream
import java.io.IOException
import java.io.InputStream
import java.io.PipedInputStream
import java.io.PipedOutputStream
import java.net.InetAddress
import java.net.ServerSocket
import java.net.Socket
import java.net.SocketException
import java.net.SocketOption
import java.net.SocketTimeoutException
import java.nio.charset.StandardCharsets
import java.nio.file.Files
import java.nio.file.Paths
import java.security.KeyStore
import java.security.SecureRandom
import java.time.Instant
import java.util.ArrayList
import java.util.Arrays
import java.util.Collections
import java.util.Comparator
import java.util.HashMap
import java.util.Locale
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicInteger
import java.util.concurrent.atomic.AtomicReference
import java.util.zip.GZIPOutputStream
import javax.net.ssl.KeyManagerFactory
import javax.net.ssl.SSLContext
import javax.net.ssl.SSLServerSocket
import javax.net.ssl.SSLSocketFactory

/**
 * Pure-JVM unit tests for [AiProfileStore], [GeminiWireTranslator], [CloudCodeHybridProxy],
 * and [AiModelManager].
 */
class HybridProxyTest {

    private var passed = 0

    private fun assertEq(label: String, expected: Any?, actual: Any?) {
        if (if (expected == null) actual != null else expected != actual) {
            throw AssertionError("$label: expected <$expected> but got <$actual>")
        }
        passed++
    }

    private fun assertNull(label: String, actual: Any?) {
        if (actual != null) {
            throw AssertionError("$label: expected null but got <$actual>")
        }
        passed++
    }

    private fun testByokModelKeys() {
        val key = AiProfileStore.makeByokModelKey("prof_123", "deepseek-chat")
        assertEq("makeByokModelKey", "agy-byok::prof_123::deepseek-chat", key)

        val parsed = AiProfileStore.parseByokModelKey(key)
        assertEq("parsed len", 2, parsed?.size ?: -1)
        assertEq("parsed profileId", "prof_123", parsed!![0])
        assertEq("parsed modelId", "deepseek-chat", parsed[1])

        val openrouter = AiProfileStore.parseByokModelKey("agy-byok::p2::anthropic/claude-sonnet-4")!!
        assertEq("openrouter profileId", "p2", openrouter[0])
        assertEq("openrouter modelId", "anthropic/claude-sonnet-4", openrouter[1])

        assertNull("non-byok key", AiProfileStore.parseByokModelKey("gemini-2.5-pro"))
        assertNull("empty profileId", AiProfileStore.parseByokModelKey("agy-byok::::gpt-4.1"))
        assertNull("empty modelId", AiProfileStore.parseByokModelKey("agy-byok::p1::"))
    }

    private fun testSchemaTypeNormalization() {
        assertEq("OBJECT", "object", GeminiWireTranslator.normalizeJsonSchemaType("OBJECT"))
        assertEq("STRING", "string", GeminiWireTranslator.normalizeJsonSchemaType("STRING"))
        assertEq("INTEGER", "integer", GeminiWireTranslator.normalizeJsonSchemaType("INTEGER"))
        assertEq("NUMBER", "number", GeminiWireTranslator.normalizeJsonSchemaType("NUMBER"))
        assertEq("BOOLEAN", "boolean", GeminiWireTranslator.normalizeJsonSchemaType("BOOLEAN"))
        assertEq("ARRAY", "array", GeminiWireTranslator.normalizeJsonSchemaType("ARRAY"))
        assertEq("UNSPECIFIED", "string", GeminiWireTranslator.normalizeJsonSchemaType("TYPE_UNSPECIFIED"))
    }

    private fun testAuthorizationHeaderPreservation() {
        assertEq(
            "preserve incoming when override null",
            "Bearer ya29.orig",
            CloudCodeHybridProxy.resolveEffectiveAuthorizationHeader("Bearer ya29.orig", null)
        )
        assertEq(
            "preserve incoming when override blank",
            "Bearer ya29.orig",
            CloudCodeHybridProxy.resolveEffectiveAuthorizationHeader("  Bearer ya29.orig  ", "   ")
        )
        assertEq(
            "override takes precedence when non-empty",
            "Bearer ya29.switched",
            CloudCodeHybridProxy.resolveEffectiveAuthorizationHeader("Bearer ya29.orig", "ya29.switched")
        )
        assertEq(
            "empty when both empty",
            "",
            CloudCodeHybridProxy.resolveEffectiveAuthorizationHeader("", "")
        )
    }

    @Throws(Exception::class)
    private fun testProxyEpochAndProjectHelpers() {
        assertEq(
            "strip epoch prefix with path",
            "/v1internal:fetchAvailableModels",
            CloudCodeHybridProxy.stripProxyEpochPrefix("/s3/v1internal:fetchAvailableModels")
        )
        assertEq("strip epoch prefix root", "/", CloudCodeHybridProxy.stripProxyEpochPrefix("/s12"))
        assertEq(
            "preserve non-epoch path",
            "/v1internal:retrieveUserQuotaSummary",
            CloudCodeHybridProxy.stripProxyEpochPrefix("/v1internal:retrieveUserQuotaSummary")
        )
        assertEq("preserve /s-non-digit path", "/stream/foo", CloudCodeHybridProxy.stripProxyEpochPrefix("/stream/foo"))

        val rewrittenBare = CloudCodeHybridProxy.maybeRewriteProjectInJson(
            "{\"project\":\"proj-old\",\"model\":\"gemini-2.5-pro\"}",
            "proj-new",
            "/v1internal:generateContent"
        )
        val rewrittenBareJson = JSONObject(rewrittenBare)
        assertEq("rewrite bare project ID", "proj-new", rewrittenBareJson.getString("project"))
        assertEq("preserve model field on bare rewrite", "gemini-2.5-pro", rewrittenBareJson.getString("model"))
        val rewrittenPrefixed = CloudCodeHybridProxy.maybeRewriteProjectInJson(
            "{\"project\":\"projects/proj-old\"}",
            "proj-new",
            "/v1internal:generateContent"
        )
        assertEq("preserve projects/ prefix", "projects/proj-new", JSONObject(rewrittenPrefixed).getString("project"))
        assertEq(
            "bypass loadCodeAssist",
            "{\"project\":\"proj-old\"}",
            CloudCodeHybridProxy.maybeRewriteProjectInJson("{\"project\":\"proj-old\"}", "proj-new", "/v1internal:loadCodeAssist")
        )

        val lcaStr = JSONObject("{\"cloudaicompanionProject\":\"proj-str\"}")
        assertEq("extract string cloudaicompanionProject", "proj-str", CloudCodeHybridProxy.extractProjectIdFromLoadCodeAssist(lcaStr))
        val lcaObj = JSONObject("{\"cloudaicompanionProject\":{\"id\":\"proj-obj\"}}")
        assertEq("extract object cloudaicompanionProject.id", "proj-obj", CloudCodeHybridProxy.extractProjectIdFromLoadCodeAssist(lcaObj))

        assertEq("reject missing override token when empty", true, CloudCodeHybridProxy.shouldRejectMissingOverrideToken(true, ""))
        assertEq("reject missing override token when null", true, CloudCodeHybridProxy.shouldRejectMissingOverrideToken(true, null))
        assertEq("accept valid override token", false, CloudCodeHybridProxy.shouldRejectMissingOverrideToken(true, "ya29.tok"))
        assertEq("do not reject when override inactive", false, CloudCodeHybridProxy.shouldRejectMissingOverrideToken(false, ""))

        assertEq("hybrid mode when token present", true, AiModelManager.shouldUseHybridGoogleMode(true, false))
        assertEq("hybrid mode when pendingAddAccount suppresses pure BYOK", true, AiModelManager.shouldUseHybridGoogleMode(false, true))
        assertEq("hybrid mode when both token and pendingAddAccount", true, AiModelManager.shouldUseHybridGoogleMode(true, true))
        assertEq("pure BYOK allowed when no token and not adding account", false, AiModelManager.shouldUseHybridGoogleMode(false, false))

        assertEq("local gateway mode when no token and not adding account", true, AiModelManager.shouldUseLocalGatewayMode(false, false))
        assertEq("no local gateway mode when token present", false, AiModelManager.shouldUseLocalGatewayMode(true, false))
        assertEq("no local gateway mode while adding account", false, AiModelManager.shouldUseLocalGatewayMode(false, true))
        assertEq("no local gateway mode when token present and adding account", false, AiModelManager.shouldUseLocalGatewayMode(true, true))

        assertEq("advertise BYOK orchestrator when enabled with profiles", true, AiModelManager.shouldAdvertiseByokOrchestrator(true, 2))
        assertEq("no BYOK orchestrator when BYOK disabled", false, AiModelManager.shouldAdvertiseByokOrchestrator(false, 2))
        assertEq("no BYOK orchestrator without usable profiles", false, AiModelManager.shouldAdvertiseByokOrchestrator(true, 0))
    }

    @Throws(Exception::class)
    private fun testExtractedWebBundleCheck() {
        var tmpBase = Paths.get(System.getProperty("java.io.tmpdir", "/tmp"))
        var createdFallbackBase = false
        if (!Files.isDirectory(tmpBase) || !Files.isWritable(tmpBase)) {
            tmpBase = Paths.get(System.getProperty("user.dir", "."), ".tmp-test")
            createdFallbackBase = !Files.exists(tmpBase)
            Files.createDirectories(tmpBase)
        }
        val tmpDir = Files.createTempDirectory(tmpBase, "agy-web-check")
        try {
            val webDir = tmpDir.toFile()
            assertEq("null webDir", false, CoreInstaller.hasExtractedWebBundle(null))
            assertEq("empty webDir", false, CoreInstaller.hasExtractedWebBundle(webDir))

            val marker = File(webDir, ".web_installed")
            val legacyMain = File(webDir, "main.js")
            Files.write(marker.toPath(), "1\n".toByteArray(StandardCharsets.UTF_8))
            Files.write(legacyMain.toPath(), "// legacy\n".toByteArray(StandardCharsets.UTF_8))
            assertEq("legacy root main.js alone is insufficient", false, CoreInstaller.hasExtractedWebBundle(webDir))

            val indexHtml = File(webDir, "index.html")
            Files.write(indexHtml.toPath(), "<html></html>".toByteArray(StandardCharsets.UTF_8))
            assertEq("missing generated/main.js", false, CoreInstaller.hasExtractedWebBundle(webDir))

            val generatedMain = File(webDir, "generated/main.js")
            generatedMain.parentFile?.mkdirs()
            Files.write(generatedMain.toPath(), "// main\n".toByteArray(StandardCharsets.UTF_8))
            assertEq("complete extracted web bundle", true, CoreInstaller.hasExtractedWebBundle(webDir))
        } finally {
            Files.walk(tmpDir)
                .sorted(Comparator.reverseOrder())
                .forEach { p ->
                    try {
                        Files.deleteIfExists(p)
                    } catch (_: Exception) {
                    }
                }
            if (createdFallbackBase) {
                try {
                    Files.deleteIfExists(tmpBase)
                } catch (_: Exception) {
                }
            }
        }
    }

    @Throws(Exception::class)
    private fun testOpenAiFunctionResponseUnderModelRole() {
        val req = JSONObject(
            "{\"contents\":[" +
                "{\"role\":\"user\",\"parts\":[{\"text\":\"hi\"}]}," +
                "{\"role\":\"model\",\"parts\":[{\"functionCall\":{\"name\":\"run_command\",\"args\":{}}}]}," +
                "{\"role\":\"model\",\"parts\":[{\"functionResponse\":" +
                "{\"name\":\"run_command\",\"response\":{\"output\":\"ok\"}}}]}]}"
        )
        val messages = GeminiWireTranslator.geminiToOpenAiRequest(req, "m", true).getJSONArray("messages")
        val last = messages.getJSONObject(messages.length() - 1)
        assertEq("last role is tool", "tool", last.optString("role"))
        assertEq("tool content", "ok", JSONObject(last.optString("content")).optString("output"))
        assertEq("tool_call_id linked", true, last.optString("tool_call_id").isNotEmpty())
        assertEq(
            "assistant turn keeps tool_calls",
            "run_command",
            messages.getJSONObject(messages.length() - 2)
                .getJSONArray("tool_calls").getJSONObject(0)
                .getJSONObject("function").optString("name")
        )
    }

    @Throws(Exception::class)
    private fun testStreamingTimeoutAndKeepAliveHelpers() {
        assertEq("streamGenerateContent is streaming", true, CloudCodeHybridProxy.isStreamingPath("/v1internal:streamGenerateContent?alt=sse"))
        assertEq("streamProxyCommand is streaming", true, CloudCodeHybridProxy.isStreamingPath("/v1internal:streamProxyCommand"))
        assertEq("loadCodeAssist is non-streaming", false, CloudCodeHybridProxy.isStreamingPath("/v1internal:loadCodeAssist"))

        assertEq("STREAM_READ_TIMEOUT_MS capped at 5 min", 300_000, CloudCodeHybridProxy.STREAM_READ_TIMEOUT_MS)
        assertEq("TCP_KEEPIDLE_SEC is 30s", 30, CloudCodeHybridProxy.TCP_KEEPIDLE_SEC)
        assertEq("TCP_KEEPINTVL_SEC is 10s", 10, CloudCodeHybridProxy.TCP_KEEPINTVL_SEC)
        assertEq("TCP_KEEPCNT_PROBES is 3", 3, CloudCodeHybridProxy.TCP_KEEPCNT_PROBES)
        assertEq("TCP_USER_TIMEOUT_MS is 60s", 60_000, CloudCodeHybridProxy.TCP_USER_TIMEOUT_MS)

        assertEq(
            "streamGenerateContent timeout",
            CloudCodeHybridProxy.STREAM_READ_TIMEOUT_MS,
            CloudCodeHybridProxy.resolveReadTimeoutMs("/v1internal:streamGenerateContent?alt=sse", false)
        )
        assertEq(
            "forceStream overrides path",
            CloudCodeHybridProxy.STREAM_READ_TIMEOUT_MS,
            CloudCodeHybridProxy.resolveReadTimeoutMs("/v1internal:generateContent", true)
        )
        assertEq(
            "non-streaming generateContent timeout",
            CloudCodeHybridProxy.GENERATE_READ_TIMEOUT_MS,
            CloudCodeHybridProxy.resolveReadTimeoutMs("/v1internal:generateContent", false)
        )
        assertEq(
            "metadata RPC timeout",
            CloudCodeHybridProxy.NON_STREAM_READ_TIMEOUT_MS,
            CloudCodeHybridProxy.resolveReadTimeoutMs("/v1internal:fetchAvailableModels", false)
        )
        assertEq(
            "loadCodeAssist timeout",
            CloudCodeHybridProxy.NON_STREAM_READ_TIMEOUT_MS,
            CloudCodeHybridProxy.resolveReadTimeoutMs("/v1internal:loadCodeAssist", false)
        )

        val keepAliveFlag = AtomicBoolean(false)
        val fakeSock = object : Socket() {
            override fun setKeepAlive(on: Boolean) {
                keepAliveFlag.set(on)
            }
        }
        val fakeDelegate = object : SSLSocketFactory() {
            override fun getDefaultCipherSuites(): Array<String> = emptyArray()
            override fun getSupportedCipherSuites(): Array<String> = emptyArray()
            override fun createSocket(): Socket = fakeSock
            override fun createSocket(s: Socket, h: String, p: Int, a: Boolean): Socket = fakeSock
            override fun createSocket(h: String, p: Int): Socket = fakeSock
            override fun createSocket(h: String, p: Int, lh: InetAddress, lp: Int): Socket = fakeSock
            override fun createSocket(h: InetAddress, p: Int): Socket = fakeSock
            override fun createSocket(a: InetAddress, p: Int, la: InetAddress, lp: Int): Socket = fakeSock
        }
        val kaFactory = CloudCodeHybridProxy.KeepAliveSSLSocketFactory(fakeDelegate)
        kaFactory.createSocket()
        assertEq("KeepAliveSSLSocketFactory sets SO_KEEPALIVE", true, keepAliveFlag.get())

        ServerSocket(0).use { ss ->
            Socket("127.0.0.1", ss.localPort).use { realSock ->
                ss.accept().use { peerSock ->
                    kaFactory.createSocket(realSock, "127.0.0.1", ss.localPort, false)
                    assertEq("real socket SO_KEEPALIVE enabled", true, realSock.keepAlive)
                    val androidSdk = TcpKeepAlive.getAndroidSdkInt()
                    if (androidSdk >= 29) {
                        ParcelFileDescriptor.fromSocket(realSock).use { pfd ->
                            val fd = pfd.fileDescriptor
                            val getsockoptInt = Os::class.java.getMethod(
                                "getsockoptInt", FileDescriptor::class.java, Int::class.javaPrimitiveType, Int::class.javaPrimitiveType
                            )
                            assertEq("real socket TCP_KEEPIDLE", 30, getsockoptInt.invoke(null, fd, 6, 4))
                            assertEq("real socket TCP_KEEPINTVL", 10, getsockoptInt.invoke(null, fd, 6, 5))
                            assertEq("real socket TCP_KEEPCNT", 3, getsockoptInt.invoke(null, fd, 6, 6))
                            assertEq("real socket TCP_USER_TIMEOUT", 60_000, getsockoptInt.invoke(null, fd, 6, 18))
                        }
                    } else if (androidSdk >= 24) {
                        val fd = realSock.javaClass.getMethod("getFileDescriptor\$").invoke(realSock) as FileDescriptor
                        val getsockoptInt = Os::class.java.getMethod(
                            "getsockoptInt", FileDescriptor::class.java, Int::class.javaPrimitiveType, Int::class.javaPrimitiveType
                        )
                        assertEq("real socket TCP_KEEPIDLE (API 24-28)", 30, getsockoptInt.invoke(null, fd, 6, 4))
                        assertEq("real socket TCP_KEEPINTVL (API 24-28)", 10, getsockoptInt.invoke(null, fd, 6, 5))
                        assertEq("real socket TCP_KEEPCNT (API 24-28)", 3, getsockoptInt.invoke(null, fd, 6, 6))
                        assertEq("real socket TCP_USER_TIMEOUT (API 24-28)", 60_000, getsockoptInt.invoke(null, fd, 6, 18))
                    } else if (androidSdk == 0) {
                        val eso = Class.forName("jdk.net.ExtendedSocketOptions")
                        @Suppress("UNCHECKED_CAST")
                        val optIdle = eso.getField("TCP_KEEPIDLE").get(null) as SocketOption<Int>
                        @Suppress("UNCHECKED_CAST")
                        val optIntvl = eso.getField("TCP_KEEPINTERVAL").get(null) as SocketOption<Int>
                        @Suppress("UNCHECKED_CAST")
                        val optCnt = eso.getField("TCP_KEEPCOUNT").get(null) as SocketOption<Int>
                        assertEq("real socket TCP_KEEPIDLE", 30, realSock.getOption(optIdle))
                        assertEq("real socket TCP_KEEPINTERVAL", 10, realSock.getOption(optIntvl))
                        assertEq("real socket TCP_KEEPCOUNT", 3, realSock.getOption(optCnt))
                    }
                    realSock.getOutputStream().write(0x5A)
                    realSock.getOutputStream().flush()
                    assertEq("real socket stays open after tuning", 0x5A, peerSock.getInputStream().read())
                }
            }
        }

        val sockOpts = ArrayList<String>()
        val linuxOk = CloudCodeHybridProxy.applyLinuxTcpKeepAliveOptions(
            CloudCodeHybridProxy.IntSockOptSetter { level, option, value ->
                sockOpts.add("$level:$option=$value")
            }
        )
        assertEq("applyLinuxTcpKeepAliveOptions succeeded", true, linuxOk)
        assertEq("4 Linux TCP options applied", 4, sockOpts.size)
        assertEq("opt[0] TCP_KEEPIDLE", "6:4=30", sockOpts[0])
        assertEq("opt[1] TCP_KEEPINTVL", "6:5=10", sockOpts[1])
        assertEq("opt[2] TCP_KEEPCNT", "6:6=3", sockOpts[2])
        assertEq("opt[3] TCP_USER_TIMEOUT", "6:18=60000", sockOpts[3])

        val userTimeoutErrOk = CloudCodeHybridProxy.applyLinuxTcpKeepAliveOptions(
            CloudCodeHybridProxy.IntSockOptSetter { _, option, _ ->
                if (option == 18) throw IOException("ENOPROTOOPT")
            }
        )
        assertEq("TCP_USER_TIMEOUT failure tolerated", true, userTimeoutErrOk)

        val idleErrOk = CloudCodeHybridProxy.applyLinuxTcpKeepAliveOptions(
            CloudCodeHybridProxy.IntSockOptSetter { _, option, _ ->
                if (option == 4) throw IOException("EPERM")
            }
        )
        assertEq("TCP_KEEPIDLE failure returns false", false, idleErrOk)
    }

    @Throws(Exception::class)
    private fun testChunkedStreamCleanAndMidStreamAbort() {
        val cleanRaw = ByteArrayOutputStream()
        val cleanTracked = CloudCodeHybridProxy.CommitTrackingOutputStream(cleanRaw)
        val cleanMetrics = CloudCodeHybridProxy.StreamMetrics()
        assertEq("not committed before write", false, cleanTracked.isCommitted())
        val sseBody = "data: {\"ok\":true}\n\n".toByteArray(StandardCharsets.UTF_8)
        CloudCodeHybridProxy.writeChunkedStreamResponse(
            200, "text/event-stream", null, ByteArrayInputStream(sseBody), cleanTracked, cleanMetrics
        )
        assertEq("committed after stream", true, cleanTracked.isCommitted())
        assertEq("clean metrics chunks", 1, cleanMetrics.getChunks())
        assertEq("clean metrics bytes", sseBody.size.toLong(), cleanMetrics.getBytes())
        val cleanSummary = cleanMetrics.formatSummary("/v1internal:streamGenerateContent?alt=sse")
        assertEq("clean summary has subPath", true, cleanSummary.contains("subPath=/v1internal:streamGenerateContent?alt=sse"))
        assertEq("clean summary has chunks=1", true, cleanSummary.contains("chunks=1"))
        assertEq("clean summary has bytes", true, cleanSummary.contains("bytes=${sseBody.size}"))
        assertEq("clean summary has elapsedMs", true, cleanSummary.contains("elapsedMs="))
        assertEq("clean summary has idleMs", true, cleanSummary.contains("idleMs="))
        val cleanWire = String(cleanRaw.toByteArray(), StandardCharsets.UTF_8)
        assertEq("chunked header present", true, cleanWire.contains("Transfer-Encoding: chunked\r\n"))
        val expectedChunk = "${java.lang.Integer.toHexString(sseBody.size)}\r\ndata: {\"ok\":true}\n\n\r\n0\r\n\r\n"
        assertEq("clean chunked payload + terminator", true, cleanWire.endsWith(expectedChunk))

        val abortRaw = ByteArrayOutputStream()
        val abortTracked = CloudCodeHybridProxy.CommitTrackingOutputStream(abortRaw)
        val abortMetrics = CloudCodeHybridProxy.StreamMetrics()
        val failingIn = object : InputStream() {
            private var calls = 0
            override fun read(): Int = throw IOException("timeout")
            override fun read(b: ByteArray, off: Int, len: Int): Int {
                if (calls++ == 0) {
                    val first = "data: part1\n\n".toByteArray(StandardCharsets.UTF_8)
                    System.arraycopy(first, 0, b, off, first.size)
                    return first.size
                }
                throw SocketTimeoutException("Read timed out")
            }
        }
        var threw = false
        try {
            CloudCodeHybridProxy.writeChunkedStreamResponse(
                200, "text/event-stream", "gzip", failingIn, abortTracked, abortMetrics
            )
        } catch (_: IOException) {
            threw = true
        }
        assertEq("mid-stream failure propagated", true, threw)
        assertEq("committed before mid-stream failure", true, abortTracked.isCommitted())
        assertEq("abort metrics chunks", 1, abortMetrics.getChunks())
        assertEq("abort metrics bytes", 13L, abortMetrics.getBytes())
        val abortSummary = abortMetrics.formatSummary("/v1internal:streamGenerateContent?alt=sse")
        assertEq("abort summary has partial bytes=13", true, abortSummary.contains("bytes=13"))
        val abortWire = String(abortRaw.toByteArray(), StandardCharsets.UTF_8)
        assertEq("preserves Content-Encoding", true, abortWire.contains("Content-Encoding: gzip\r\n"))
        assertEq("omits 0 terminator on mid-stream abort", false, abortWire.contains("0\r\n\r\n"))
        assertEq("no duplicate HTTP/1.1 502 injected", false, abortWire.contains("HTTP/1.1 502"))
    }

    @Throws(Exception::class)
    private fun testPreHeaderRetryAndCancelWatcher() {
        assertEq("Connection reset retryable", true, CloudCodeHybridProxy.isRetryablePreHeaderIoException(SocketException("Connection reset")))
        assertEq("EOFException retryable", true, CloudCodeHybridProxy.isRetryablePreHeaderIoException(EOFException("unexpected end of stream")))
        assertEq("SocketTimeoutException not retried", false, CloudCodeHybridProxy.isRetryablePreHeaderIoException(SocketTimeoutException("timeout")))

        val freshFlags = ArrayList<Boolean>()
        val ok = CloudCodeHybridProxy.openWithPreHeaderRetry(
            CloudCodeHybridProxy.UpstreamAttemptOpener { forceFreshConnection ->
                freshFlags.add(forceFreshConnection)
                if (!forceFreshConnection) throw SocketException("Connection reset")
                "recovered"
            },
            AtomicBoolean(false)
        )
        assertEq("recovered on fresh retry", "recovered", ok)
        assertEq("two attempts made", 2, freshFlags.size)
        assertEq("first attempt pooled", false, freshFlags[0])
        assertEq("second attempt Connection: close", true, freshFlags[1])

        val cancelAttempts = AtomicInteger(0)
        var cancelThrew = false
        try {
            CloudCodeHybridProxy.openWithPreHeaderRetry(
                CloudCodeHybridProxy.UpstreamAttemptOpener<String> {
                    cancelAttempts.incrementAndGet()
                    throw SocketException("Connection reset")
                },
                AtomicBoolean(true)
            )
        } catch (_: IOException) {
            cancelThrew = true
        }
        assertEq("cancelled error propagated", true, cancelThrew)
        assertEq("no retry after cancel", 1, cancelAttempts.get())

        val peerWrite = PipedOutputStream()
        val localRead = PipedInputStream(peerWrite)
        val disconnectLatch = CountDownLatch(1)
        val watcher = CloudCodeHybridProxy.ClientDisconnectWatcher(localRead, Runnable { disconnectLatch.countDown() })
        peerWrite.close()
        val fired = disconnectLatch.await(2000, TimeUnit.MILLISECONDS)
        assertEq("disconnect watcher triggered on peer EOF", true, fired)
        assertEq("watcher recorded disconnect", true, watcher.wasDisconnected())
        localRead.close()

        val cleanPeerWrite = PipedOutputStream()
        val cleanLocalRead = PipedInputStream(cleanPeerWrite)
        val cleanFired = AtomicBoolean(false)
        val cleanWatcher = CloudCodeHybridProxy.ClientDisconnectWatcher(cleanLocalRead, Runnable { cleanFired.set(true) })
        cleanWatcher.stop()
        cleanPeerWrite.close()
        cleanLocalRead.close()
        Thread.sleep(50)
        assertEq("stopped watcher ignores close", false, cleanFired.get())
    }

    private fun testDirectCloudCodeBypassGate() {
        assertEq("google-only direct bypass (no BYOK, no switch)", false, AiModelManager.shouldUseLocalCloudCodeProxy(true, false, 0, false))
        assertEq("BYOK disabled with saved profiles still bypasses proxy", false, AiModelManager.shouldUseLocalCloudCodeProxy(true, false, 2, false))
        assertEq("BYOK enabled with 0 usable profiles still bypasses proxy", false, AiModelManager.shouldUseLocalCloudCodeProxy(true, true, 0, false))
        assertEq("BYOK enabled with usable profile uses local proxy", true, AiModelManager.shouldUseLocalCloudCodeProxy(true, true, 1, false))
        assertEq("seamless account switch override uses local proxy even with BYOK off", true, AiModelManager.shouldUseLocalCloudCodeProxy(true, false, 0, true))
        assertEq("BYOK + seamless account switch uses local proxy", true, AiModelManager.shouldUseLocalCloudCodeProxy(true, true, 1, true))
        assertEq("no-login BYOK gateway mode never uses CloudCode proxy", false, AiModelManager.shouldUseLocalCloudCodeProxy(false, false, 0, false))
        assertEq("non-hybrid mode ignores BYOK and account override for CloudCode proxy", false, AiModelManager.shouldUseLocalCloudCodeProxy(false, true, 2, true))
    }

    private fun testRuntimeCloudCodeUrlTransitions() {
        assertNull("direct -> direct is no-op (keeps unpinned default)", CloudCodeHybridProxy.resolveRuntimeCloudCodeUrl(false, false, 45260, 1))
        assertEq("direct -> proxy routes to /cloudcode/s1", "http://127.0.0.1:45260/cloudcode/s1", CloudCodeHybridProxy.resolveRuntimeCloudCodeUrl(true, false, 45260, 1))
        assertEq("proxy -> proxy increments epoch for cache invalidation", "http://127.0.0.1:45260/cloudcode/s2", CloudCodeHybridProxy.resolveRuntimeCloudCodeUrl(true, true, 45260, 2))
        assertEq("proxy -> direct switches back to https://daily-cloudcode-pa.googleapis.com", "https://daily-cloudcode-pa.googleapis.com", CloudCodeHybridProxy.resolveRuntimeCloudCodeUrl(false, true, 45260, 3))

        CloudCodeHybridProxy.setCoreRoutedThroughProxy(true)
        assertEq("coreRoutedThroughProxy reflects set(true)", true, CloudCodeHybridProxy.isCoreRoutedThroughProxy())
        CloudCodeHybridProxy.clearSwitchedAccountOverride()
        assertEq("clearSwitchedAccountOverride resets override flag", false, CloudCodeHybridProxy.hasSwitchedAccountOverride())
        assertEq("clearSwitchedAccountOverride resets routed flag", false, CloudCodeHybridProxy.isCoreRoutedThroughProxy())
    }

    @Throws(Exception::class)
    private fun testSerializedTransitionAndRestartFallback() {
        assertEq("APPLIED Direct->Proxy does not restart", false, CloudCodeHybridProxy.shouldRestartCoreAfterFailedTransition(CloudCodeHybridProxy.TransitionResult.APPLIED, true, false))
        assertEq("APPLIED Proxy->Direct does not restart", false, CloudCodeHybridProxy.shouldRestartCoreAfterFailedTransition(CloudCodeHybridProxy.TransitionResult.APPLIED, false, true))
        assertEq("SKIPPED_CORE_RESTARTING Direct->Proxy NEVER triggers spurious double-restart", false, CloudCodeHybridProxy.shouldRestartCoreAfterFailedTransition(CloudCodeHybridProxy.TransitionResult.SKIPPED_CORE_RESTARTING, true, false))
        assertEq("SKIPPED_CORE_RESTARTING Proxy->Direct NEVER triggers spurious double-restart", false, CloudCodeHybridProxy.shouldRestartCoreAfterFailedTransition(CloudCodeHybridProxy.TransitionResult.SKIPPED_CORE_RESTARTING, false, true))
        assertEq("RPC_FAILED Direct->Proxy MUST restart core", true, CloudCodeHybridProxy.shouldRestartCoreAfterFailedTransition(CloudCodeHybridProxy.TransitionResult.RPC_FAILED, true, false))
        assertEq("RPC_FAILED Proxy->Direct MUST restart core", true, CloudCodeHybridProxy.shouldRestartCoreAfterFailedTransition(CloudCodeHybridProxy.TransitionResult.RPC_FAILED, false, true))
        assertEq("RPC_FAILED Proxy->Proxy (already proxied) does not force restart", false, CloudCodeHybridProxy.shouldRestartCoreAfterFailedTransition(CloudCodeHybridProxy.TransitionResult.RPC_FAILED, true, true))
        assertEq("RPC_FAILED Direct->Direct does not restart", false, CloudCodeHybridProxy.shouldRestartCoreAfterFailedTransition(CloudCodeHybridProxy.TransitionResult.RPC_FAILED, false, false))

        assertEq("boolean overload succeeded Direct->Proxy does not restart", false, CloudCodeHybridProxy.shouldRestartCoreAfterFailedTransition(true, true, false))
        assertEq("boolean overload failed Direct->Proxy restarts", true, CloudCodeHybridProxy.shouldRestartCoreAfterFailedTransition(false, true, false))

        val prevUrl = CoreRuntimeState.serverUrl
        val prevPort = CoreRuntimeState.httpsPort
        val prevCsrf = CoreRuntimeState.csrfToken
        val prevRestarting = CoreRuntimeState.restarting
        val prevGen = CoreRuntimeState.readyGeneration
        try {
            CoreRuntimeState.serverUrl = "https://127.0.0.1:45257"
            CoreRuntimeState.httpsPort = 45257
            CoreRuntimeState.csrfToken = "csrf-gen-5"
            CoreRuntimeState.restarting = false
            CoreRuntimeState.readyGeneration = 5
            CloudCodeHybridProxy.clearSwitchedAccountOverride()

            val alwaysProxy = object : CloudCodeHybridProxy.RuntimeTransitionStateProvider {
                override fun shouldUseLocalProxy(): Boolean = true
                override fun resolveGatewayPort(): Int = 45260
            }

            val failRes = CloudCodeHybridProxy.applyRuntimeCloudCodeTransition(
                alwaysProxy,
                CloudCodeHybridProxy.CloudCodeUrlPoster { port, csrf, _, _ ->
                    assertEq("port passed from lock", 45257, port)
                    assertEq("csrf passed from lock", "csrf-gen-5", csrf)
                    false
                }
            )
            assertEq("failed poster returns RPC_FAILED", CloudCodeHybridProxy.TransitionResult.RPC_FAILED, failRes)
            assertEq("failed POST keeps coreRoutedThroughProxy=false", false, CloudCodeHybridProxy.isCoreRoutedThroughProxy())

            val staleOkRes = CloudCodeHybridProxy.applyRuntimeCloudCodeTransition(
                alwaysProxy,
                CloudCodeHybridProxy.CloudCodeUrlPoster { _, _, _, _ ->
                    CoreRuntimeState.readyGeneration = 6
                    true
                }
            )
            assertEq("stale generation (post=true) returns SKIPPED_CORE_RESTARTING", CloudCodeHybridProxy.TransitionResult.SKIPPED_CORE_RESTARTING, staleOkRes)
            assertEq("stale POST does not clobber coreRoutedThroughProxy", false, CloudCodeHybridProxy.isCoreRoutedThroughProxy())

            CoreRuntimeState.readyGeneration = 7
            val killedMidRpcRes = CloudCodeHybridProxy.applyRuntimeCloudCodeTransition(
                alwaysProxy,
                CloudCodeHybridProxy.CloudCodeUrlPoster { _, _, _, _ ->
                    CoreRuntimeState.serverUrl = null
                    CoreRuntimeState.restarting = true
                    false
                }
            )
            assertEq("core killed mid-RPC returns SKIPPED_CORE_RESTARTING (not RPC_FAILED)", CloudCodeHybridProxy.TransitionResult.SKIPPED_CORE_RESTARTING, killedMidRpcRes)

            val skippedPosts = AtomicInteger(0)
            val alreadyRestartingRes = CloudCodeHybridProxy.applyRuntimeCloudCodeTransition(
                alwaysProxy,
                CloudCodeHybridProxy.CloudCodeUrlPoster { _, _, _, _ ->
                    skippedPosts.incrementAndGet()
                    true
                }
            )
            assertEq("restarting core returns SKIPPED_CORE_RESTARTING", CloudCodeHybridProxy.TransitionResult.SKIPPED_CORE_RESTARTING, alreadyRestartingRes)
            assertEq("restarting core skips POST entirely", 0, skippedPosts.get())

            CoreRuntimeState.serverUrl = "https://127.0.0.1:45257"
            CoreRuntimeState.restarting = false
            CoreRuntimeState.readyGeneration = 8
            CloudCodeHybridProxy.setCoreRoutedThroughProxy(true)

            val latestDesiredProxy = AtomicBoolean(false)
            val firstEnteredPost = CountDownLatch(1)
            val releaseFirstPost = CountDownLatch(1)
            val inFlight = AtomicInteger(0)
            val maxConcurrent = AtomicInteger(0)
            val postedUrls = Collections.synchronizedList(ArrayList<String>())

            val dynamicState = object : CloudCodeHybridProxy.RuntimeTransitionStateProvider {
                override fun shouldUseLocalProxy(): Boolean = latestDesiredProxy.get()
                override fun resolveGatewayPort(): Int = 45260
            }
            val gatedPoster = CloudCodeHybridProxy.CloudCodeUrlPoster { _, _, url, _ ->
                val cur = inFlight.incrementAndGet()
                if (cur > maxConcurrent.get()) maxConcurrent.set(cur)
                postedUrls.add(url)
                firstEnteredPost.countDown()
                try {
                    releaseFirstPost.await(3, TimeUnit.SECONDS)
                } catch (_: InterruptedException) {
                    Thread.currentThread().interrupt()
                }
                inFlight.decrementAndGet()
                true
            }

            val r1 = AtomicReference<CloudCodeHybridProxy.TransitionResult>()
            val r2 = AtomicReference<CloudCodeHybridProxy.TransitionResult>()
            val t1 = Thread { r1.set(CloudCodeHybridProxy.applyRuntimeCloudCodeTransition(dynamicState, gatedPoster)) }
            val t2 = Thread { r2.set(CloudCodeHybridProxy.applyRuntimeCloudCodeTransition(dynamicState, gatedPoster)) }
            t1.start()
            assertEq("t1 entered poster", true, firstEnteredPost.await(3, TimeUnit.SECONDS))
            t2.start()
            Thread.sleep(25)
            releaseFirstPost.countDown()
            t1.join(3000)
            t2.join(3000)
            assertEq("concurrent SetCloudCodeURL strictly serialized", 1, maxConcurrent.get())
            assertEq("t1 succeeded", CloudCodeHybridProxy.TransitionResult.APPLIED, r1.get())
            assertEq("t2 re-evaluated latest state inside lock and succeeded as Direct->Direct no-op", CloudCodeHybridProxy.TransitionResult.APPLIED, r2.get())
            assertEq("only one Proxy->Direct POST sent (queued caller did not post stale Proxy URL)", 1, postedUrls.size)
            assertEq("posted URL is direct Google endpoint", "https://daily-cloudcode-pa.googleapis.com", postedUrls[0])
            assertEq("final coreRoutedThroughProxy matches latest desired state (false)", false, CloudCodeHybridProxy.isCoreRoutedThroughProxy())

            latestDesiredProxy.set(true)
            val dir2Entered = CountDownLatch(1)
            val dir2Release = CountDownLatch(1)
            val dir2Urls = Collections.synchronizedList(ArrayList<String>())
            val dir2Poster = CloudCodeHybridProxy.CloudCodeUrlPoster { _, _, url, _ ->
                dir2Urls.add(url)
                if (dir2Urls.size == 1) {
                    dir2Entered.countDown()
                    try {
                        dir2Release.await(3, TimeUnit.SECONDS)
                    } catch (_: InterruptedException) {
                        Thread.currentThread().interrupt()
                    }
                }
                true
            }
            val t3 = Thread { CloudCodeHybridProxy.applyRuntimeCloudCodeTransition(dynamicState, dir2Poster) }
            val t4 = Thread { CloudCodeHybridProxy.applyRuntimeCloudCodeTransition(dynamicState, dir2Poster) }
            t3.start()
            assertEq("t3 entered poster", true, dir2Entered.await(3, TimeUnit.SECONDS))
            latestDesiredProxy.set(false)
            t4.start()
            Thread.sleep(25)
            dir2Release.countDown()
            t3.join(3000)
            t4.join(3000)
            assertEq("two serialized transitions applied (Proxy then Direct)", 2, dir2Urls.size)
            assertEq("first transition routed to local proxy", true, dir2Urls[0].contains("/cloudcode/"))
            assertEq("second transition re-evaluated latest Direct target", "https://daily-cloudcode-pa.googleapis.com", dir2Urls[1])
            assertEq("final coreRoutedThroughProxy is false after toggle on->off", false, CloudCodeHybridProxy.isCoreRoutedThroughProxy())

            assertNull("no launch override before scope", AiModelManager.getLaunchCloudCodeProxyModeOverride())
            AiModelManager.runWithLaunchCloudCodeProxyMode(true, Runnable {
                assertEq("outer launch override true", true, AiModelManager.getLaunchCloudCodeProxyModeOverride())
                AiModelManager.runWithLaunchCloudCodeProxyMode(false, Runnable {
                    assertEq("nested launch override false", false, AiModelManager.getLaunchCloudCodeProxyModeOverride())
                })
                assertEq("restored outer launch override true", true, AiModelManager.getLaunchCloudCodeProxyModeOverride())
            })
            assertNull("launch override cleared after scope", AiModelManager.getLaunchCloudCodeProxyModeOverride())

            CoreRuntimeState.serverUrl = null
            CoreRuntimeState.restarting = true
            CloudCodeHybridProxy.clearSwitchedAccountOverride()
            assertEq("override refused while core restarting", false, CloudCodeHybridProxy.setSwitchedAccountOverrideIfCoreRunning("acct-stale"))
            assertEq("hasSwitchedAccountOverride stays false while restarting", false, CloudCodeHybridProxy.hasSwitchedAccountOverride())

            CoreRuntimeState.serverUrl = "https://127.0.0.1:45257"
            CoreRuntimeState.restarting = false
            assertEq("override accepted while core running", true, CloudCodeHybridProxy.setSwitchedAccountOverrideIfCoreRunning("acct-live"))
            assertEq("hasSwitchedAccountOverride becomes true when running", true, CloudCodeHybridProxy.hasSwitchedAccountOverride())

            // Direct->Proxy launch-pinning tests
            assertEq("shouldRestartCoreForDirectToProxy(true, false) MUST restart", true, CloudCodeHybridProxy.shouldRestartCoreForDirectToProxy(true, false))
            assertEq("shouldRestartCoreForDirectToProxy(true, true) does not restart", false, CloudCodeHybridProxy.shouldRestartCoreForDirectToProxy(true, true))
            assertEq("shouldRestartCoreForDirectToProxy(false, false) does not restart", false, CloudCodeHybridProxy.shouldRestartCoreForDirectToProxy(false, false))
            assertEq("shouldRestartCoreForDirectToProxy(false, true) does not restart", false, CloudCodeHybridProxy.shouldRestartCoreForDirectToProxy(false, true))

            CloudCodeHybridProxy.clearSwitchedAccountOverride()
            assertEq("clearSwitchedAccountOverride resets launched flag", false, CloudCodeHybridProxy.isCoreLaunchedWithProxy())
            CloudCodeHybridProxy.setCoreRoutedThroughProxy(true)
            assertEq("setCoreRoutedThroughProxy does not overwrite coreLaunchedWithProxy", false, CloudCodeHybridProxy.isCoreLaunchedWithProxy())
            CloudCodeHybridProxy.setCoreLaunchedWithProxy(true)
            assertEq("coreLaunchedWithProxy reflects set(true)", true, CloudCodeHybridProxy.isCoreLaunchedWithProxy())
            CloudCodeHybridProxy.clearSwitchedAccountOverride()
            assertEq("clearSwitchedAccountOverride clears launched flag after set(true)", false, CloudCodeHybridProxy.isCoreLaunchedWithProxy())

            val hybridPostCount = AtomicInteger(0)
            val hybridPostResult = AtomicBoolean(true)
            val hybridWantProxy = AtomicBoolean(true)
            val hybridState = object : CloudCodeHybridProxy.RuntimeTransitionStateProvider {
                override fun shouldUseLocalProxy(): Boolean = hybridWantProxy.get()
                override fun resolveGatewayPort(): Int = 45260
            }
            val hybridPoster = CloudCodeHybridProxy.CloudCodeUrlPoster { _, _, _, _ ->
                hybridPostCount.incrementAndGet()
                hybridPostResult.get()
            }

            // 1. Direct-launched core + BYOK enabled -> MUST restart without SetCloudCodeURL POST
            CoreRuntimeState.serverUrl = "https://127.0.0.1:45257"
            CoreRuntimeState.httpsPort = 45257
            CoreRuntimeState.csrfToken = "csrf-hybrid"
            CoreRuntimeState.restarting = false
            CoreRuntimeState.readyGeneration = 10
            CloudCodeHybridProxy.setCoreLaunchedWithProxy(false)
            CloudCodeHybridProxy.setCoreRoutedThroughProxy(false)
            hybridWantProxy.set(true)
            hybridPostCount.set(0)
            assertEq("Direct->Proxy on unpinned core restarts", true, CloudCodeHybridProxy.applyHybridTransitionOrNeedsRestart(hybridState, hybridPoster))
            assertEq("Direct->Proxy on unpinned core skips SetCloudCodeURL POST", 0, hybridPostCount.get())

            // 2. Direct-launched core that was previously switched via SetCloudCodeURL (e.g. account switch) -> STILL MUST restart
            CloudCodeHybridProxy.setCoreLaunchedWithProxy(false)
            CloudCodeHybridProxy.setCoreRoutedThroughProxy(true)
            hybridWantProxy.set(true)
            hybridPostCount.set(0)
            assertEq("Direct-launched core routed via runtime SetCloudCodeURL still restarts on BYOK save", true, CloudCodeHybridProxy.applyHybridTransitionOrNeedsRestart(hybridState, hybridPoster))
            assertEq("Direct-launched runtime-routed core skips SetCloudCodeURL POST", 0, hybridPostCount.get())

            // 3. Direct-launched core + Direct->Direct -> no restart, no POST
            CloudCodeHybridProxy.setCoreLaunchedWithProxy(false)
            CloudCodeHybridProxy.setCoreRoutedThroughProxy(false)
            hybridWantProxy.set(false)
            hybridPostCount.set(0)
            assertEq("Direct->Direct does not restart", false, CloudCodeHybridProxy.applyHybridTransitionOrNeedsRestart(hybridState, hybridPoster))
            assertEq("Direct->Direct sends no POST", 0, hybridPostCount.get())

            // 4. Proxy-launched core + Proxy->Proxy -> live SetCloudCodeURL refresh, no restart
            CloudCodeHybridProxy.setCoreLaunchedWithProxy(true)
            CloudCodeHybridProxy.setCoreRoutedThroughProxy(true)
            hybridWantProxy.set(true)
            hybridPostResult.set(true)
            hybridPostCount.set(0)
            assertEq("Proxy->Proxy does live refresh without restart", false, CloudCodeHybridProxy.applyHybridTransitionOrNeedsRestart(hybridState, hybridPoster))
            assertEq("Proxy->Proxy sends SetCloudCodeURL POST", 1, hybridPostCount.get())

            // 5. Proxy-launched core + Proxy->Proxy RPC failure -> still no restart
            hybridPostResult.set(false)
            hybridPostCount.set(0)
            assertEq("Proxy->Proxy RPC failure does not force restart", false, CloudCodeHybridProxy.applyHybridTransitionOrNeedsRestart(hybridState, hybridPoster))
            assertEq("Proxy->Proxy RPC failure attempted POST", 1, hybridPostCount.get())

            // 6. Proxy-launched core + Proxy->Direct ok -> live switch, no restart
            hybridWantProxy.set(false)
            hybridPostResult.set(true)
            hybridPostCount.set(0)
            assertEq("Proxy->Direct success does not restart", false, CloudCodeHybridProxy.applyHybridTransitionOrNeedsRestart(hybridState, hybridPoster))
            assertEq("Proxy->Direct sends POST", 1, hybridPostCount.get())
            assertEq("Proxy->Direct updates routed flag to false", false, CloudCodeHybridProxy.isCoreRoutedThroughProxy())

            // 7. Re-enable BYOK after Proxy->Direct on a proxy-launched core -> live switch, no restart
            hybridWantProxy.set(true)
            hybridPostResult.set(true)
            hybridPostCount.set(0)
            assertEq("Re-enable on proxy-launched core stays live", false, CloudCodeHybridProxy.applyHybridTransitionOrNeedsRestart(hybridState, hybridPoster))
            assertEq("Re-enable on proxy-launched core sends POST", 1, hybridPostCount.get())
            assertEq("Re-enable updates routed flag to true", true, CloudCodeHybridProxy.isCoreRoutedThroughProxy())

            // 8. Proxy-launched core + Proxy->Direct RPC failure -> restarts core
            hybridWantProxy.set(false)
            hybridPostResult.set(false)
            hybridPostCount.set(0)
            assertEq("Proxy->Direct RPC failure restarts core", true, CloudCodeHybridProxy.applyHybridTransitionOrNeedsRestart(hybridState, hybridPoster))
            assertEq("Proxy->Direct RPC failure attempted POST", 1, hybridPostCount.get())

            // 9. Stopped / restarting core -> never restarts and sends no POST
            CloudCodeHybridProxy.setCoreLaunchedWithProxy(false)
            CloudCodeHybridProxy.setCoreRoutedThroughProxy(false)
            hybridWantProxy.set(true)
            hybridPostCount.set(0)
            CoreRuntimeState.restarting = true
            assertEq("restarting core returns false for Direct->Proxy", false, CloudCodeHybridProxy.applyHybridTransitionOrNeedsRestart(hybridState, hybridPoster))
            CoreRuntimeState.restarting = false
            CoreRuntimeState.serverUrl = null
            assertEq("stopped core returns false for Direct->Proxy", false, CloudCodeHybridProxy.applyHybridTransitionOrNeedsRestart(hybridState, hybridPoster))
            assertEq("stopped/restarting core sends no POST", 0, hybridPostCount.get())
        } finally {
            CoreRuntimeState.serverUrl = prevUrl
            CoreRuntimeState.httpsPort = prevPort
            CoreRuntimeState.csrfToken = prevCsrf
            CoreRuntimeState.restarting = prevRestarting
            CoreRuntimeState.readyGeneration = prevGen
            CloudCodeHybridProxy.clearSwitchedAccountOverride()
        }
    }

    private fun decodeBase64(b64: String): ByteArray {
        val table = IntArray(128) { -1 }
        for (i in 0 until 26) table['A'.code + i] = i
        for (i in 0 until 26) table['a'.code + i] = 26 + i
        for (i in 0 until 10) table['0'.code + i] = 52 + i
        table['+'.code] = 62
        table['/'.code] = 63
        val out = ByteArrayOutputStream()
        var buf = 0
        var bits = 0
        for (i in 0 until b64.length) {
            val c = b64[i]
            if (c == '=') break
            if (c.code >= 128 || table[c.code] < 0) continue
            buf = (buf shl 6) or table[c.code]
            bits += 6
            if (bits >= 8) {
                bits -= 8
                out.write((buf shr bits) and 0xFF)
            }
        }
        return out.toByteArray()
    }

    @Throws(Exception::class)
    private fun openLoopbackTlsServer(pkcs12B64: String): SSLServerSocket {
        val ks = KeyStore.getInstance("PKCS12")
        val pass = "testpass".toCharArray()
        ks.load(ByteArrayInputStream(decodeBase64(pkcs12B64)), pass)
        val kmf = KeyManagerFactory.getInstance(KeyManagerFactory.getDefaultAlgorithm())
        kmf.init(ks, pass)
        val sc = SSLContext.getInstance("TLS")
        sc.init(kmf.keyManagers, null, SecureRandom())
        return sc.serverSocketFactory.createServerSocket(0, 4, InetAddress.getByName("127.0.0.1")) as SSLServerSocket
    }

    @Throws(Exception::class)
    private fun testPureByokAndTranslatorChunkedFramingAndMetrics() {
        val anthSse = "data: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_1\",\"model\":\"claude\",\"usage\":{\"input_tokens\":5}}}\n\n" +
            "data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"Hello\"}}\n\n" +
            "data: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":2}}\n\n"
        val anthCleanRaw = ByteArrayOutputStream()
        AiModelManager.streamAnthropicSseToOpenAi(
            ByteArrayInputStream(anthSse.toByteArray(StandardCharsets.UTF_8)), "claude", anthCleanRaw
        )
        val anthCleanWire = String(anthCleanRaw.toByteArray(), StandardCharsets.UTF_8)
        assertEq("Anthropic->OpenAI SSE uses chunked encoding", true, anthCleanWire.contains("Transfer-Encoding: chunked\r\n"))
        assertEq("Anthropic->OpenAI SSE contains translated text", true, anthCleanWire.contains("\"content\":\"Hello\""))
        assertEq("Anthropic->OpenAI SSE ends with framed [DONE] + 0 terminator", true, anthCleanWire.endsWith("e\r\ndata: [DONE]\n\n\r\n0\r\n\r\n"))

        val anthAbortRaw = ByteArrayOutputStream()
        val anthAbortTracked = CloudCodeHybridProxy.CommitTrackingOutputStream(anthAbortRaw)
        val failingAnthIn = object : InputStream() {
            private val first =
                ("data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"Part1\"}}\n\n")
                    .toByteArray(StandardCharsets.UTF_8)
            private var pos = 0

            override fun read(): Int {
                if (pos < first.size) return first[pos++].toInt() and 0xFF
                throw SocketTimeoutException("upstream stalled")
            }

            override fun read(b: ByteArray, off: Int, len: Int): Int {
                if (pos < first.size) {
                    val n = minOf(len, first.size - pos)
                    System.arraycopy(first, pos, b, off, n)
                    pos += n
                    return n
                }
                throw SocketTimeoutException("upstream stalled")
            }
        }
        var anthThrew = false
        try {
            AiModelManager.streamAnthropicSseToOpenAi(failingAnthIn, "claude", anthAbortTracked)
        } catch (_: IOException) {
            anthThrew = true
        }
        assertEq("Anthropic->OpenAI mid-stream IOException propagated", true, anthThrew)
        assertEq("Anthropic->OpenAI committed before drop", true, anthAbortTracked.isCommitted())
        val anthAbortWire = String(anthAbortRaw.toByteArray(), StandardCharsets.UTF_8)
        assertEq("Anthropic->OpenAI abort has chunked header", true, anthAbortWire.contains("Transfer-Encoding: chunked\r\n"))
        assertEq("Anthropic->OpenAI abort omits [DONE]", false, anthAbortWire.contains("data: [DONE]"))
        assertEq("Anthropic->OpenAI abort omits 0 terminator", false, anthAbortWire.contains("0\r\n\r\n"))

        ServerSocket(0, 4, InetAddress.getByName("127.0.0.1")).use { ss ->
            val port = ss.localPort
            val server = Thread {
                try {
                    ss.accept().use { s1 ->
                        s1.soTimeout = 3000
                        s1.getInputStream().read(ByteArray(2048))
                        val out = s1.getOutputStream()
                        val chunk = "data: {\"choices\":[{\"delta\":{\"content\":\"Hi\"}}]}\n\ndata: [DONE]\n\n"
                        val resp = "HTTP/1.1 200 OK\r\nContent-Type: text/event-stream\r\n" +
                            "Transfer-Encoding: chunked\r\nConnection: close\r\n\r\n" +
                            "${java.lang.Integer.toHexString(chunk.length)}\r\n$chunk\r\n0\r\n\r\n"
                        out.write(resp.toByteArray(StandardCharsets.UTF_8))
                        out.flush()
                    }
                    ss.accept().use { s2 ->
                        s2.soTimeout = 3000
                        s2.getInputStream().read(ByteArray(2048))
                        val out = s2.getOutputStream()
                        val partial = "data: {\"choices\":[{\"delta\":{\"content\":\"Cut\"}}]}\n\n"
                        val resp = "HTTP/1.1 200 OK\r\nContent-Type: text/event-stream\r\n" +
                            "Transfer-Encoding: chunked\r\nConnection: close\r\n\r\n" +
                            "${java.lang.Integer.toHexString(partial.length)}\r\n$partial\r\n"
                        out.write(resp.toByteArray(StandardCharsets.UTF_8))
                        out.flush()
                    }
                } catch (_: Throwable) {
                }
            }
            server.start()

            val spec = AiProfileStore.ProfileSpec(
                "p1", "LocalMock", "custom", "sk-test",
                "http://127.0.0.1:$port/v1", "openai", true, 0, false,
                Collections.singletonList("gpt-test"),
                Collections.singletonList("gpt-test"),
                Collections.emptyList(),
                null
            )
            val req = JSONObject("{\"model\":\"gpt-test\",\"stream\":true,\"messages\":[]}")

            val cleanOut = ByteArrayOutputStream()
            val res1 = AiModelManager.attemptOpenAiChat(spec, req, 60_000L, CloudCodeHybridProxy.CommitTrackingOutputStream(cleanOut))
            assertEq("Pure BYOK clean OpenAI SSE succeeds", AiModelManager.AttemptOutcome.SUCCEEDED, res1.outcome)
            val wire1 = String(cleanOut.toByteArray(), StandardCharsets.UTF_8)
            assertEq("Pure BYOK clean OpenAI SSE has chunked header", true, wire1.contains("Transfer-Encoding: chunked\r\n"))
            assertEq("Pure BYOK clean OpenAI SSE ends with 0 terminator", true, wire1.endsWith("0\r\n\r\n"))

            val dropOut = ByteArrayOutputStream()
            val dropTracked = CloudCodeHybridProxy.CommitTrackingOutputStream(dropOut)
            val res2 = AiModelManager.attemptOpenAiChat(spec, req, 60_000L, dropTracked)
            assertEq("Pure BYOK mid-stream drop returns COMMITTED_ERROR", AiModelManager.AttemptOutcome.COMMITTED_ERROR, res2.outcome)
            assertEq("Pure BYOK mid-stream drop marked committed", true, dropTracked.isCommitted())
            val wire2 = String(dropOut.toByteArray(), StandardCharsets.UTF_8)
            assertEq("Pure BYOK mid-stream drop has chunked header", true, wire2.contains("Transfer-Encoding: chunked\r\n"))
            assertEq("Pure BYOK mid-stream drop omits 0 terminator", false, wire2.contains("0\r\n\r\n"))
            server.join(3000)
        }

        val oaiSse = "data: {\"choices\":[{\"delta\":{\"content\":\"Hi\"},\"finish_reason\":null}]}\n\n" +
            "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"
        val trClean = ByteArrayOutputStream()
        val trMetrics = CloudCodeHybridProxy.StreamMetrics()
        GeminiWireTranslator.streamOpenAiSseToCloudCode(
            ByteArrayInputStream(oaiSse.toByteArray(StandardCharsets.UTF_8)), trClean, trMetrics
        )
        val trCleanWire = String(trClean.toByteArray(), StandardCharsets.UTF_8)
        assertEq("GeminiWireTranslator OpenAI SSE chunked header", true, trCleanWire.contains("Transfer-Encoding: chunked\r\n"))
        assertEq("GeminiWireTranslator OpenAI SSE ends with 0 terminator", true, trCleanWire.endsWith("0\r\n\r\n"))
        assertEq("GeminiWireTranslator updates StreamMetrics chunks", true, trMetrics.getChunks() >= 2)
        assertEq("GeminiWireTranslator updates StreamMetrics bytes", true, trMetrics.getBytes() > 0L)

        val trAbort = ByteArrayOutputStream()
        val trAbortMetrics = CloudCodeHybridProxy.StreamMetrics()
        val failingOaiIn = object : InputStream() {
            private val first =
                ("data: {\"choices\":[{\"delta\":{\"content\":\"Part\"},\"finish_reason\":null}]}\n\n")
                    .toByteArray(StandardCharsets.UTF_8)
            private var pos = 0

            override fun read(): Int {
                if (pos < first.size) return first[pos++].toInt() and 0xFF
                throw IOException("connection reset")
            }

            override fun read(b: ByteArray, off: Int, len: Int): Int {
                if (pos < first.size) {
                    val n = minOf(len, first.size - pos)
                    System.arraycopy(first, pos, b, off, n)
                    pos += n
                    return n
                }
                throw IOException("connection reset")
            }
        }
        var trThrew = false
        try {
            GeminiWireTranslator.streamOpenAiSseToCloudCode(failingOaiIn, trAbort, trAbortMetrics)
        } catch (_: IOException) {
            trThrew = true
        }
        assertEq("GeminiWireTranslator mid-stream failure propagated", true, trThrew)
        assertEq("GeminiWireTranslator abort preserves partial chunk count", 1, trAbortMetrics.getChunks())
        assertEq("GeminiWireTranslator abort preserves partial bytes", true, trAbortMetrics.getBytes() > 0L)
        val trAbortWire = String(trAbort.toByteArray(), StandardCharsets.UTF_8)
        assertEq("GeminiWireTranslator abort omits 0 terminator", false, trAbortWire.contains("0\r\n\r\n"))
    }

    @Throws(Exception::class)
    private fun testPostSetCloudCodeUrlCertificatePinning() {
        val pinnedCertPem = decodeBase64(TEST_PINNED_CERT_PEM_B64)
        val pinnedFactory = CloudCodeHybridProxy.createPinnedSslSocketFactory(ByteArrayInputStream(pinnedCertPem))

        assertEq("null sslFactory fails closed", false, CloudCodeHybridProxy.postSetCloudCodeUrl(45257, "csrf", "http://127.0.0.1:45260/cloudcode/s1", true, null))

        val untrustedHttpRequests = AtomicInteger(0)
        openLoopbackTlsServer(TEST_UNTRUSTED_P12_B64).use { untrustedServer ->
            val port = untrustedServer.localPort
            val t = Thread {
                try {
                    untrustedServer.accept().use { s ->
                        s.soTimeout = 3000
                        val b = s.getInputStream().read()
                        if (b != -1) untrustedHttpRequests.incrementAndGet()
                    }
                } catch (_: Throwable) {
                }
            }
            t.start()
            val rejected = CloudCodeHybridProxy.postSetCloudCodeUrl(
                port, "csrf-pin", "http://127.0.0.1:45260/cloudcode/s1", true, pinnedFactory
            )
            assertEq("untrusted self-signed cert rejected", false, rejected)
            t.join(3000)
            assertEq("untrusted server never received HTTP payload", 0, untrustedHttpRequests.get())
        }

        val receivedReq = AtomicReference("")
        openLoopbackTlsServer(TEST_PINNED_P12_B64).use { pinnedServer ->
            val port = pinnedServer.localPort
            val t = Thread {
                try {
                    pinnedServer.accept().use { s ->
                        s.soTimeout = 3000
                        val streamIn = s.getInputStream()
                        val acc = ByteArrayOutputStream()
                        val buf = ByteArray(2048)
                        while (true) {
                            val n = streamIn.read(buf)
                            if (n <= 0) break
                            acc.write(buf, 0, n)
                            val req = String(acc.toByteArray(), StandardCharsets.UTF_8)
                            val hdrEnd = req.indexOf("\r\n\r\n")
                            if (hdrEnd >= 0) {
                                var cl = 0
                                for (line in req.substring(0, hdrEnd).split("\r\n")) {
                                    val c = line.indexOf(':')
                                    if (c > 0 && "content-length".equals(line.substring(0, c).trim(), ignoreCase = true)) {
                                        cl = line.substring(c + 1).trim().toInt()
                                    }
                                }
                                if (acc.size() >= hdrEnd + 4 + cl) {
                                    receivedReq.set(req)
                                    break
                                }
                            }
                        }
                        val out = s.getOutputStream()
                        out.write(
                            "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: 2\r\nConnection: close\r\n\r\n{}"
                                .toByteArray(StandardCharsets.UTF_8)
                        )
                        out.flush()
                    }
                } catch (_: Throwable) {
                }
            }
            t.start()
            val accepted = CloudCodeHybridProxy.postSetCloudCodeUrl(
                port, "csrf-pin", "http://127.0.0.1:45260/cloudcode/s9", true, pinnedFactory
            )
            assertEq("matching pinned cert accepted", true, accepted)
            t.join(3000)
            val req = receivedReq.get()
            assertEq("POST SetCloudCodeURL path sent", true, req.contains("POST /exa.language_server_pb.LanguageServerService/SetCloudCodeURL"))
            assertEq("CSRF token header sent", true, req.contains("csrf-pin"))
            val bodySplit = req.indexOf("\r\n\r\n")
            assertEq("request has HTTP header/body separator", true, bodySplit > 0)
            val parsedBody = JSONObject(req.substring(bodySplit + 4))
            assertEq("target cloudCodeUrl sent", "http://127.0.0.1:45260/cloudcode/s9", parsedBody.getString("url"))
        }

        val bundledCert = File("app/src/main/res/raw/agy_core_cert.pem")
        if (bundledCert.isFile) {
            val realCorePin = FileInputStream(bundledCert).use { CloudCodeHybridProxy.createPinnedSslSocketFactory(it) }
            openLoopbackTlsServer(TEST_UNTRUSTED_P12_B64).use { untrustedServer ->
                val port = untrustedServer.localPort
                val t = Thread {
                    try {
                        untrustedServer.accept().use { s ->
                            s.soTimeout = 3000
                            s.getInputStream().read()
                        }
                    } catch (_: Throwable) {
                    }
                }
                t.start()
                val rejectedByRealCert = CloudCodeHybridProxy.postSetCloudCodeUrl(
                    port, "csrf", "http://127.0.0.1:45260/cloudcode/s1", true, realCorePin
                )
                assertEq("real agy_core_cert.pem pin rejects untrusted self-signed cert", false, rejectedByRealCert)
                t.join(3000)
            }
        }
    }

    private fun testStrictOAuthPassthroughContract() {
        assertEq("canonical default CloudCode reset URL", "https://daily-cloudcode-pa.googleapis.com", CloudCodeHybridProxy.DEFAULT_CLOUDCODE_URL)
        assertEq("strict passthrough disables switched account override", false, CloudCodeHybridProxy.shouldApplySwitchedAccountOverride(true, "acct-android-1"))
        assertEq("local mode honors switched account override", true, CloudCodeHybridProxy.shouldApplySwitchedAccountOverride(false, "acct-android-1"))
        assertEq("local mode ignores empty override", false, CloudCodeHybridProxy.shouldApplySwitchedAccountOverride(false, ""))

        assertEq(
            "strict passthrough preserves Desktop Bearer token verbatim",
            "Bearer ya29.desktop-token",
            CloudCodeHybridProxy.resolveEffectiveAuthorizationHeader("Bearer ya29.desktop-token", "ya29.android-override", true)
        )
        assertEq(
            "local mode overrides incoming Bearer when override token present",
            "Bearer ya29.android-override",
            CloudCodeHybridProxy.resolveEffectiveAuthorizationHeader("Bearer ya29.desktop-token", "ya29.android-override", false)
        )

        val desktopBody = "{\"project\":\"desktop-proj-123\",\"model\":\"gemini-2.5-pro\"}"
        assertEq(
            "strict passthrough never rewrites project",
            desktopBody,
            CloudCodeHybridProxy.maybeRewriteProjectInJson(desktopBody, "android-proj-999", "/v1internal:generateContent", true)
        )
        val localRewritten = CloudCodeHybridProxy.maybeRewriteProjectInJson(desktopBody, "android-proj-999", "/v1internal:generateContent", false)
        assertEq("local mode still rewrites project", true, localRewritten.contains("android-proj-999"))

        assertEq("strict passthrough never caches loadCodeAssist project", false, CloudCodeHybridProxy.shouldCacheLoadCodeAssistProject(true, true, true))
        assertEq("local mode caches loadCodeAssist project when active account present", true, CloudCodeHybridProxy.shouldCacheLoadCodeAssistProject(false, true, true))
        assertEq("local mode skips cache when no active account", false, CloudCodeHybridProxy.shouldCacheLoadCodeAssistProject(false, true, false))
    }

    @Throws(Exception::class)
    private fun gzipBytes(plain: ByteArray): ByteArray {
        val baos = ByteArrayOutputStream()
        GZIPOutputStream(baos).use { it.write(plain) }
        return baos.toByteArray()
    }

    @Throws(Exception::class)
    private fun testGunzipDecompressionBombCapAndHttp413() {
        val smallPlain = "{\"hello\":\"world\"}".toByteArray(StandardCharsets.UTF_8)
        val smallGz = gzipBytes(smallPlain)
        assertEq("gunzip within cap matches plaintext", "{\"hello\":\"world\"}", String(CloudCodeHybridProxy.gunzip(smallGz, 1024), StandardCharsets.UTF_8))

        val zeros16k = ByteArray(16 * 1024)
        val gz16k = gzipBytes(zeros16k)
        var threwCap = false
        try {
            CloudCodeHybridProxy.gunzip(gz16k, 4096)
        } catch (_: CloudCodeHybridProxy.DecompressedPayloadTooLargeException) {
            threwCap = true
        }
        assertEq("gunzip exceeding maxBytes throws DecompressedPayloadTooLargeException", true, threwCap)

        val gzBombOut = ByteArrayOutputStream()
        GZIPOutputStream(gzBombOut).use { gos ->
            val block = ByteArray(64 * 1024)
            val totalToWrite = CloudCodeHybridProxy.MAX_DECOMPRESSED_BYTES + 8192
            var written = 0
            while (written < totalToWrite) {
                val chunk = minOf(block.size, totalToWrite - written)
                gos.write(block, 0, chunk)
                written += chunk
            }
        }
        val gzBomb = gzBombOut.toByteArray()
        assertEq("gzip bomb compressed size is tiny (<256 KiB)", true, gzBomb.size < 256 * 1024)

        val hdrs = HashMap<String, String>()
        hdrs["Content-Type"] = "application/json"
        hdrs["Content-Encoding"] = "gzip"
        val httpResp = ByteArrayOutputStream()
        CloudCodeHybridProxy.handle(null, "POST", "/v1internal:generateContent", hdrs, gzBomb, null, httpResp, true)
        val respStr = String(httpResp.toByteArray(), StandardCharsets.UTF_8)
        assertEq("handle(..., true) returns HTTP 413 for gzip bomb", true, respStr.startsWith("HTTP/1.1 413 "))
        assertEq("413 body contains code 413", true, respStr.contains("\"code\":413"))
    }

    private fun testStrictOAuthOrchestratorStateIsolation() {
        CloudCodeHybridProxy.setOrchestratorStateForTest(false, false, "gemini-local-fallback")
        CloudCodeHybridProxy.setOrchestratorStateForTest(true, true, "gemini-strict-fallback")

        assertEq("local mode routes gemini-pro-orchestrator to local fallback when no native orchestrator", "gemini-local-fallback", CloudCodeHybridProxy.resolveEffectiveOrchestratorModel("gemini-pro-orchestrator", false))
        assertEq("strict LAN mode keeps native gemini-pro-orchestrator unaffected by local state", "gemini-pro-orchestrator", CloudCodeHybridProxy.resolveEffectiveOrchestratorModel("gemini-pro-orchestrator", true))
        assertEq("local mode routes hybrid orchestrator to local fallback", "gemini-local-fallback", CloudCodeHybridProxy.resolveEffectiveOrchestratorModel("gemini-pro-orchestrator-hybrid", false))
        assertEq("strict LAN mode routes hybrid orchestrator to strict fallback", "gemini-strict-fallback", CloudCodeHybridProxy.resolveEffectiveOrchestratorModel("gemini-pro-orchestrator-hybrid", true))

        CloudCodeHybridProxy.setOrchestratorStateForTest(true, false, "agy-byok::lan::gpt-4.1")
        assertEq("local fallback unchanged after strict LAN mutation", "gemini-local-fallback", CloudCodeHybridProxy.getOrchestratorStateForTest(false).syntheticOrchestratorFallbackModel)
        assertEq("strict LAN fallback updated independently", "agy-byok::lan::gpt-4.1", CloudCodeHybridProxy.resolveEffectiveOrchestratorModel("gemini-pro-orchestrator", true))

        CloudCodeHybridProxy.setOrchestratorStateForTest(false, false, null)
        CloudCodeHybridProxy.setOrchestratorStateForTest(true, false, null)
    }

    @Throws(Exception::class)
    private fun testCatalogExhaustedOrchestratorQuota() {
        val now = 1800000000000L
        val futureIso = Instant.ofEpochMilli(now + 3600000L).toString()
        val pastIso = Instant.ofEpochMilli(now - 60000L).toString()

        val healthy = JSONObject().put("quotaInfo", JSONObject().put("remainingFraction", 1.0).put("resetTime", futureIso))
        assertEq("healthy quota not exhausted", false, CloudCodeHybridProxy.isCatalogQuotaExhausted(healthy, now))

        val exhaustedFuture = JSONObject().put("quotaInfo", JSONObject().put("remainingFraction", 0.0).put("resetTime", futureIso))
        assertEq("exhausted future reset is exhausted", true, CloudCodeHybridProxy.isCatalogQuotaExhausted(exhaustedFuture, now))

        val exhaustedPast = JSONObject().put("quotaInfo", JSONObject().put("remainingFraction", 0.0).put("resetTime", pastIso))
        assertEq("exhausted past reset no longer exhausted", false, CloudCodeHybridProxy.isCatalogQuotaExhausted(exhaustedPast, now))

        val protoReset = JSONObject().put(
            "quotaInfo",
            JSONObject().put("remainingFraction", 0.0).put("resetTime", JSONObject().put("seconds", (now + 3600000L) / 1000L).put("nanos", 0))
        )
        assertEq("proto timestamp future reset is exhausted", true, CloudCodeHybridProxy.isCatalogQuotaExhausted(protoReset, now))

        val numericReset = JSONObject().put("quotaInfo", JSONObject().put("remainingFraction", 0.0).put("resetTime", (now + 3600000L) / 1000L))
        assertEq("numeric seconds future reset is exhausted", true, CloudCodeHybridProxy.isCatalogQuotaExhausted(numericReset, now))

        val noQuota = JSONObject().put("displayName", "No quota")
        assertEq("missing quotaInfo not exhausted", false, CloudCodeHybridProxy.isCatalogQuotaExhausted(noQuota, now))
    }

    @Throws(Exception::class)
    private fun testLocalModelCatalogEntryAndThinkingBudget() {
        val localTextOnly = CloudCodeHybridProxy.buildCatalogModelEntry(
            "Qwen 2.5 Coder 7B", "MODEL_PLACEHOLDER_M200", true, false, 8192L, 4096L, "Local", false
        )
        assertEq("local text-only supportsImages=false", false, localTextOnly.getBoolean("supportsImages"))
        assertEq("local tagTitle=Local", "Local", localTextOnly.getString("tagTitle"))
        assertEq("local real maxTokens preserved", 8192L, localTextOnly.getLong("maxTokens"))
        assertEq("8192 ctx thinkingBudget = 2048", 2048L, localTextOnly.getLong("thinkingBudget"))
        val mime = localTextOnly.getJSONObject("supportedMimeTypes")
        assertEq("text-only mime has only 1 entry", 1, mime.length())
        assertEq("text-only mime allows text/plain", true, mime.getBoolean("text/plain"))

        val tinyCtx = CloudCodeHybridProxy.buildCatalogModelEntry("Tiny", "MODEL_PLACEHOLDER_M201", true, false, 2048L, 1024L, "Local", false)
        assertEq("tiny ctx thinkingBudget floored and capped at maxOutputTokens/2", 512L, tinyCtx.getLong("thinkingBudget"))

        val bigCtx = CloudCodeHybridProxy.buildCatalogModelEntry("Big", "MODEL_PLACEHOLDER_M202", true, true, 128000L, 16384L, "API Key", false)
        assertEq("big ctx thinkingBudget capped at maxOutputTokens/2 (8192)", 8192L, bigCtx.getLong("thinkingBudget"))
        val bigCtx32k = CloudCodeHybridProxy.buildCatalogModelEntry("Big32k", "MODEL_PLACEHOLDER_M202", true, true, 128000L, 32768L, "API Key", false)
        assertEq("big ctx 32768 thinkingBudget capped at 16384", 16384L, bigCtx32k.getLong("thinkingBudget"))
        assertEq("vision model supportsImages=true", true, bigCtx.getBoolean("supportsImages"))
        assertEq("vision model allows image/png", true, bigCtx.getJSONObject("supportedMimeTypes").getBoolean("image/png"))

        assertEq("compact local catalog maxTokens floored to 131072", 131072L, CloudCodeHybridProxy.resolveCatalogMaxTokens(8192L, true, true))
        assertEq("compact local 32k catalog maxTokens floored to 131072", 131072L, CloudCodeHybridProxy.resolveCatalogMaxTokens(32768L, true, true))
        assertEq("non-compact local catalog preserves real 8192", 8192L, CloudCodeHybridProxy.resolveCatalogMaxTokens(8192L, true, false))
        assertEq("cloud catalog preserves 128000", 128000L, CloudCodeHybridProxy.resolveCatalogMaxTokens(128000L, false, true))

        assertEq("placeholder M1520 parses to 1520", 1520, CloudCodeHybridProxy.parsePlaceholderSlot("MODEL_PLACEHOLDER_M1520"))
        assertEq("placeholder with models/ prefix", 1500, CloudCodeHybridProxy.parsePlaceholderSlot("models/MODEL_PLACEHOLDER_M1500"))
        assertEq("placeholder orchestrator slot", 1650, CloudCodeHybridProxy.parsePlaceholderSlot("model_placeholder_m1650"))
        assertEq("real google model is not placeholder", -1, CloudCodeHybridProxy.parsePlaceholderSlot("gemini-2.5-pro"))
        assertEq("low slot rejected", -1, CloudCodeHybridProxy.parsePlaceholderSlot("MODEL_PLACEHOLDER_M12"))
        assertEq("garbage rejected", -1, CloudCodeHybridProxy.parsePlaceholderSlot("MODEL_PLACEHOLDER_Mabc"))
        assertEq("null rejected", -1, CloudCodeHybridProxy.parsePlaceholderSlot(null))

        assertEq("normalizeByokModelKey strips models/ prefix", "agy-byok::auto::tokenplan/deepseek-v4.1", CloudCodeHybridProxy.normalizeByokModelKey("models/agy-byok::auto::tokenplan/deepseek-v4.1"))
        assertEq("normalizeByokModelKey strips resource path prefix", "agy-byok::p1::gpt-4.1", CloudCodeHybridProxy.normalizeByokModelKey("projects/x/locations/y/models/agy-byok::p1::gpt-4.1"))
        assertEq("normalizeByokModelKey keeps direct key unchanged", "agy-byok::auto::deepseek-chat", CloudCodeHybridProxy.normalizeByokModelKey("  agy-byok::auto::deepseek-chat  "))
        assertEq("normalizeByokModelKey leaves google model unchanged", "gemini-2.5-pro", CloudCodeHybridProxy.normalizeByokModelKey("gemini-2.5-pro"))

        CloudCodeHybridProxy.setOrchestratorStateForTest(true, false, null)
        val uninitOrchResp = ByteArrayOutputStream()
        val orchBody = "{\"model\":\"MODEL_PLACEHOLDER_M1650\",\"request\":{\"contents\":[]}}".toByteArray(StandardCharsets.UTF_8)
        CloudCodeHybridProxy.handle(null, "POST", "/v1internal:generateContent", HashMap(), orchBody, null, uninitOrchResp, true)
        val uninitOrchStr = String(uninitOrchResp.toByteArray(), StandardCharsets.UTF_8)
        assertEq("uninitialized synthetic orchestrator returns HTTP 400 (never upstream 404)", true, uninitOrchStr.startsWith("HTTP/1.1 400 "))
    }

    @Throws(Exception::class)
    private fun testLoopbackContextDetectionAndModelParsing() {
        assertEq("127.0.0.1 is loopback", true, AiModelManager.isLoopbackBaseUrl("http://127.0.0.1:8080/v1"))
        assertEq("localhost is loopback", true, AiModelManager.isLoopbackBaseUrl("http://localhost:11434/v1"))
        assertEq("[::1] is loopback", true, AiModelManager.isLoopbackBaseUrl("http://[::1]:8080/v1"))
        assertEq("cloud url is not loopback", false, AiModelManager.isLoopbackBaseUrl("https://api.openai.com/v1"))

        val arr = JSONArray()
            .put(JSONObject().put("id", "qwen2.5-coder-7b-instruct").put("meta", JSONObject().put("n_ctx_train", 32768L)))
            .put(JSONObject().put("id", "qwen2.5-vl-7b").put("n_ctx", 16384L))
            .put(JSONObject().put("id", "custom-text").put("supportsImages", true))

        val discovered = JSONArray()
        AiModelManager.parseOpenAiOrAnthropicModelArray(arr, discovered, false, true, 0L)
        assertEq("meta.n_ctx_train used when no liveServerCtx or n_ctx", 32768L, discovered.getJSONObject(0).getLong("maxTokens"))
        assertEq("non-vl loopback supportsImages=false", false, discovered.getJSONObject(0).getBoolean("supportsImages"))
        assertEq("item n_ctx used when no liveServerCtx", 16384L, discovered.getJSONObject(1).getLong("maxTokens"))
        assertEq("vl loopback supportsImages=true", true, discovered.getJSONObject(1).getBoolean("supportsImages"))
        assertEq("loopback fallback ctx=8192", 8192L, discovered.getJSONObject(2).getLong("maxTokens"))
        assertEq("explicit supportsImages honored", true, discovered.getJSONObject(2).getBoolean("supportsImages"))

        val discoveredLive = JSONArray()
        AiModelManager.parseOpenAiOrAnthropicModelArray(arr, discoveredLive, false, true, 6144L)
        assertEq("liveServerCtx takes top priority", 6144L, discoveredLive.getJSONObject(0).getLong("maxTokens"))

        val gwArr = JSONArray()
            .put(JSONObject().put("id", "deepseek/deepseek-v4.1-flash-eco").put("context_window", 1000000L).put("max_output_tokens", 65536L))
            .put(JSONObject().put("id", "vendor/camel-ctx").put("contextWindow", 1048576L).put("max_output_tokens", 65536L))
            .put(JSONObject().put("id", "vendor/legacy-ctx").put("context_length", 200000L))
            .put(JSONObject().put("id", "vendor/no-ctx"))
        val gwDiscovered = JSONArray()
        AiModelManager.parseOpenAiOrAnthropicModelArray(gwArr, gwDiscovered, false, false, 0L)
        assertEq("context_window parsed for non-loopback catalog", 1000000L, gwDiscovered.getJSONObject(0).getLong("maxTokens"))
        assertEq("context_window max_output_tokens capped at 32768", 32768L, gwDiscovered.getJSONObject(0).getLong("maxOutputTokens"))
        assertEq("contextWindow camelCase parsed", 1048576L, gwDiscovered.getJSONObject(1).getLong("maxTokens"))
        assertEq("contextWindow max_output_tokens capped at 32768", 32768L, gwDiscovered.getJSONObject(1).getLong("maxOutputTokens"))
        assertEq("legacy context_length still parsed", 200000L, gwDiscovered.getJSONObject(2).getLong("maxTokens"))
        assertEq("missing context fields fall back to 128000", 128000L, gwDiscovered.getJSONObject(3).getLong("maxTokens"))

        val gwLive = JSONArray()
        AiModelManager.parseOpenAiOrAnthropicModelArray(gwArr, gwLive, false, true, 6144L)
        assertEq("liveServerCtx overrides context_window", 6144L, gwLive.getJSONObject(0).getLong("maxTokens"))
    }

    private fun testLocalModelLoaderHook() {
        val captured = arrayOfNulls<String>(1)
        val capturedTimeout = IntArray(1)
        CloudCodeHybridProxy.setLocalModelLoader(object : CloudCodeHybridProxy.LocalModelLoader {
            override fun ensureLoaded(context: Context?, modelId: String?, timeoutMs: Int): Boolean {
                captured[0] = modelId
                capturedTimeout[0] = timeoutMs
                return true
            }
        })
        try {
            val loader = CloudCodeHybridProxy.getLocalModelLoader()
            assertEq("loader hook registered", true, loader != null)
            val ok = loader!!.ensureLoaded(null, "qwen2.5-coder", 90000)
            assertEq("loader hook returns true", true, ok)
            assertEq("loader hook modelId", "qwen2.5-coder", captured[0])
            assertEq("loader hook timeout", 90000, capturedTimeout[0])
        } finally {
            CloudCodeHybridProxy.setLocalModelLoader(null)
        }
        assertEq("loader hook cleared", true, CloudCodeHybridProxy.getLocalModelLoader() == null)
    }

    @Throws(Exception::class)
    private fun testLocalModelLoaderRequestGuardAndErrorJsonEscaping() {
        val hostileModelId = "qwen\"2.5\\bad\n{\"injected\":true}"
        val errJsonStr = CloudCodeHybridProxy.buildLoaderFailureErrorJson(hostileModelId)
        val parsedErr = JSONObject(errJsonStr)
        assertEq("escaped loader error has exactly 1 key", 1, parsedErr.length())
        assertEq("escaped loader error preserves exact modelId", "Local model loader failed to load $hostileModelId", parsedErr.getString("error"))

        val beginCount = AtomicInteger()
        val endCount = AtomicInteger()
        val inFlight = AtomicInteger()
        val inFlightDuringEnsure = AtomicInteger()
        val inFlightDuringUpstream = AtomicInteger()
        val lastCapturedReqBody = AtomicReference<String>()
        val serverMode = AtomicInteger(0)

        ServerSocket(0, 16, InetAddress.getByName("127.0.0.1")).use { ss ->
            val port = ss.localPort
            val serverThread = Thread {
                for (handled in 0 until 4) {
                    try {
                        ss.accept().use { s ->
                            inFlightDuringUpstream.set(inFlight.get())
                            val streamIn = s.getInputStream()
                            val hdrBuf = ByteArrayOutputStream()
                            var contentLen = 0
                            var prev3 = 0
                            var prev2 = 0
                            var prev1 = 0
                            while (true) {
                                val b = streamIn.read()
                                if (b == -1) break
                                hdrBuf.write(b)
                                if (prev3 == '\r'.code && prev2 == '\n'.code && prev1 == '\r'.code && b == '\n'.code) break
                                prev3 = prev2
                                prev2 = prev1
                                prev1 = b
                            }
                            val hdrs = String(hdrBuf.toByteArray(), StandardCharsets.UTF_8)
                            for (line in hdrs.split("\r\n")) {
                                if (line.lowercase(Locale.US).startsWith("content-length:")) {
                                    contentLen = line.substring("content-length:".length).trim().toInt()
                                }
                            }
                            val reqBodyBytes = ByteArray(contentLen)
                            var read = 0
                            while (read < contentLen) {
                                val n = streamIn.read(reqBodyBytes, read, contentLen - read)
                                if (n < 0) break
                                read += n
                            }
                            lastCapturedReqBody.set(String(reqBodyBytes, StandardCharsets.UTF_8))

                            val out = s.getOutputStream()
                            val mode = serverMode.get()
                            if (mode == 0) {
                                val body = "{\"choices\":[{\"finish_reason\":\"stop\",\"message\":{\"role\":\"assistant\",\"content\":\"ok\"}}]}"
                                    .toByteArray(StandardCharsets.UTF_8)
                                out.write(("HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: ${body.size}\r\nConnection: close\r\n\r\n").toByteArray(StandardCharsets.UTF_8))
                                out.write(body)
                            } else if (mode == 1) {
                                val body = ("data: {\"choices\":[{\"delta\":{\"content\":\"hi\"},\"finish_reason\":null}]}\n\n" +
                                    "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n" +
                                    "data: [DONE]\n\n").toByteArray(StandardCharsets.UTF_8)
                                out.write(("HTTP/1.1 200 OK\r\nContent-Type: text/event-stream\r\nContent-Length: ${body.size}\r\nConnection: close\r\n\r\n").toByteArray(StandardCharsets.UTF_8))
                                out.write(body)
                            } else {
                                val body = "{\"error\":\"upstream boom\"}".toByteArray(StandardCharsets.UTF_8)
                                out.write(("HTTP/1.1 500 Internal Server Error\r\nContent-Type: application/json\r\nContent-Length: ${body.size}\r\nConnection: close\r\n\r\n").toByteArray(StandardCharsets.UTF_8))
                                out.write(body)
                            }
                            out.flush()
                        }
                    } catch (_: Exception) {
                    }
                }
            }
            serverThread.isDaemon = true
            serverThread.start()

            val rawProfile = JSONObject()
                .put("id", "local-test")
                .put("name", "Local Test")
                .put("provider", "custom")
                .put("wireProtocol", "openai")
                .put("baseUrl", "http://127.0.0.1:$port/v1")
                .put("apiKey", "")
                .put("managedLocalLlm", true)
                .put(
                    "models",
                    JSONArray().put(
                        JSONObject().put("modelId", "qwen-text-only").put("supportsImages", false)
                            .put("maxTokens", 4096L).put("maxOutputTokens", 2048L)
                    )
                )
            val localSpec = AiProfileStore.ProfileSpec(
                "local-test", "Local Test", "custom", "",
                "http://127.0.0.1:$port/v1", "openai", true, 0, false,
                Collections.singletonList("qwen-text-only"),
                Collections.singletonList("qwen-text-only"),
                Collections.emptyList(), rawProfile
            )

            val shouldLoadSucceed = booleanArrayOf(true)
            val shouldLoaderThrow = booleanArrayOf(false)
            CloudCodeHybridProxy.setLocalModelLoader(object : CloudCodeHybridProxy.LocalModelLoader {
                override fun ensureLoaded(context: Context?, modelId: String?, timeoutMs: Int): Boolean {
                    inFlightDuringEnsure.set(inFlight.get())
                    if (shouldLoaderThrow[0]) throw RuntimeException("simulated loader crash")
                    return shouldLoadSucceed[0]
                }

                override fun beginRequest() {
                    beginCount.incrementAndGet()
                    inFlight.incrementAndGet()
                }

                override fun endRequest() {
                    endCount.incrementAndGet()
                    inFlight.decrementAndGet()
                }
            })

            try {
                val geminiReqWithImg = JSONObject()
                    .put(
                        "contents",
                        JSONArray().put(
                            JSONObject().put("role", "user").put(
                                "parts",
                                JSONArray()
                                    .put(JSONObject().put("text", "Analyze"))
                                    .put(
                                        JSONObject().put(
                                            "inlineData",
                                            JSONObject().put("mimeType", "image/png").put("data", "SECRET_BASE64")
                                        )
                                    )
                            )
                        )
                    )
                    .put("generationConfig", JSONObject().put("maxOutputTokens", 65536))
                serverMode.set(0)
                val r1 = CloudCodeHybridProxy.executeByokAttempt(
                    null, localSpec, "qwen-text-only", "", geminiReqWithImg, false, 60_000L,
                    CloudCodeHybridProxy.CommitTrackingOutputStream(ByteArrayOutputStream()),
                    null, null, null
                )
                assertEq("non-stream local attempt succeeded", CloudCodeHybridProxy.AttemptOutcome.SUCCEEDED, r1.outcome)
                assertEq("inFlight=1 during ensureLoaded", 1, inFlightDuringEnsure.get())
                assertEq("inFlight=1 during upstream request", 1, inFlightDuringUpstream.get())
                assertEq("balanced begin/end after non-stream success", 1, beginCount.get())
                assertEq("endCount=1 after non-stream success", 1, endCount.get())
                assertEq("inFlight returns to 0", 0, inFlight.get())
                val sentReq = JSONObject(lastCapturedReqBody.get())
                assertEq("local max_tokens clamped to 2048", 2048, sentReq.getInt("max_tokens"))
                val sentContent = sentReq.getJSONArray("messages").getJSONObject(0).getString("content")
                assertEq("text-only local strips base64 payload", false, sentContent.contains("SECRET_BASE64"))
                assertEq("text-only local keeps omitted-image note", true, sentContent.contains("Image omitted"))

                serverMode.set(1)
                val sseClientOut = ByteArrayOutputStream()
                val r2 = CloudCodeHybridProxy.executeByokAttempt(
                    null, localSpec, "qwen-text-only", "",
                    JSONObject().put(
                        "contents",
                        JSONArray().put(
                            JSONObject().put("role", "user")
                                .put("parts", JSONArray().put(JSONObject().put("text", "hi")))
                        )
                    ),
                    true, 60_000L,
                    CloudCodeHybridProxy.CommitTrackingOutputStream(sseClientOut),
                    null, null, null
                )
                assertEq("stream local attempt succeeded", CloudCodeHybridProxy.AttemptOutcome.SUCCEEDED, r2.outcome)
                assertEq("inFlight=1 during SSE stream", 1, inFlightDuringUpstream.get())
                assertEq("beginCount=2 after stream success", 2, beginCount.get())
                assertEq("endCount=2 after stream success", 2, endCount.get())
                assertEq("inFlight=0 after stream success", 0, inFlight.get())

                shouldLoadSucceed[0] = false
                val r3 = CloudCodeHybridProxy.executeByokAttempt(
                    null, localSpec, hostileModelId, "", JSONObject(), false, 60_000L,
                    CloudCodeHybridProxy.CommitTrackingOutputStream(ByteArrayOutputStream()),
                    null, null, null
                )
                assertEq("load failure returns 503", 503, r3.httpStatus)
                assertEq("load failure parses as valid JSON", "Local model loader failed to load $hostileModelId", JSONObject(r3.errorBody).getString("error"))
                assertEq("beginCount=3 after load failure", 3, beginCount.get())
                assertEq("endCount=3 after load failure", 3, endCount.get())
                assertEq("inFlight=0 after load failure", 0, inFlight.get())

                shouldLoaderThrow[0] = true
                val r4 = CloudCodeHybridProxy.executeByokAttempt(
                    null, localSpec, "qwen-text-only", "", JSONObject(), false, 60_000L,
                    CloudCodeHybridProxy.CommitTrackingOutputStream(ByteArrayOutputStream()),
                    null, null, null
                )
                assertEq("loader throw returns retryable", CloudCodeHybridProxy.AttemptOutcome.FAILOVER_RETRYABLE, r4.outcome)
                assertEq("beginCount=4 after loader throw", 4, beginCount.get())
                assertEq("endCount=4 after loader throw", 4, endCount.get())
                assertEq("inFlight=0 after loader throw", 0, inFlight.get())

                shouldLoaderThrow[0] = false
                shouldLoadSucceed[0] = true
                serverMode.set(2)
                val r5 = CloudCodeHybridProxy.executeByokAttempt(
                    null, localSpec, "qwen-text-only", "",
                    JSONObject().put(
                        "contents",
                        JSONArray().put(
                            JSONObject().put("role", "user")
                                .put("parts", JSONArray().put(JSONObject().put("text", "boom")))
                        )
                    ),
                    false, 60_000L,
                    CloudCodeHybridProxy.CommitTrackingOutputStream(ByteArrayOutputStream()),
                    null, null, null
                )
                assertEq("upstream 500 status captured", 500, r5.httpStatus)
                assertEq("beginCount=5 after upstream 500", 5, beginCount.get())
                assertEq("endCount=5 after upstream 500", 5, endCount.get())
                assertEq("inFlight=0 after upstream 500", 0, inFlight.get())

                serverMode.set(0)
                val oaiReq = JSONObject()
                    .put("model", "qwen-text-only")
                    .put("messages", JSONArray().put(JSONObject().put("role", "user").put("content", "ping")))
                val r6 = AiModelManager.attemptOpenAiChat(
                    null, localSpec, oaiReq, 60_000L,
                    CloudCodeHybridProxy.CommitTrackingOutputStream(ByteArrayOutputStream())
                )
                assertEq("attemptOpenAiChat local succeeded", AiModelManager.AttemptOutcome.SUCCEEDED, r6.outcome)
                assertEq("beginCount=6 after attemptOpenAiChat", 6, beginCount.get())
                assertEq("endCount=6 after attemptOpenAiChat", 6, endCount.get())
                assertEq("inFlight=0 after attemptOpenAiChat", 0, inFlight.get())
            } finally {
                CloudCodeHybridProxy.setLocalModelLoader(null)
            }
        }
    }

    @Throws(Exception::class)
    private fun testHardenedLoopbackUrlVisionAndContextClamping() {
        assertEq("reject ftp://localhost", false, AiModelManager.isLoopbackBaseUrl("ftp://localhost/v1"))
        assertEq("reject invalid://localhost.evil.com", false, AiModelManager.isLoopbackBaseUrl("invalid://localhost.evil.com/v1"))
        assertEq("reject localhost.evil.com", false, AiModelManager.isLoopbackBaseUrl("http://localhost.evil.com/v1"))
        assertEq("reject crafted query loopback", false, AiModelManager.isLoopbackBaseUrl("foo://evil.com/://127.0.0.1"))
        assertEq("accept bare host:port loopback", true, AiModelManager.isLoopbackBaseUrl("127.0.0.1:8080/v1"))

        assertEq("vllm-llama-3-8b is not vision", false, AiModelManager.inferLoopbackVisionModel("vllm-llama-3-8b"))
        assertEq("gemma-3-1b-it is not vision", false, AiModelManager.inferLoopbackVisionModel("gemma-3-1b-it"))
        assertEq("gemma-3-4b-it is vision", true, AiModelManager.inferLoopbackVisionModel("gemma-3-4b-it"))
        assertEq("internvl2-8b is vision", true, AiModelManager.inferLoopbackVisionModel("internvl2-8b"))

        val arr = JSONArray()
            .put(JSONObject().put("id", "local-small").put("n_ctx", 4096L))
            .put(JSONObject().put("id", "cloud-zero-ctx").put("context_length", 0L).put("max_context_length", 16384L).put("max_output_tokens", 32768L))
        val discoveredLocal = JSONArray()
        AiModelManager.parseOpenAiOrAnthropicModelArray(arr, discoveredLocal, false, true, 0L)
        assertEq("loopback n_ctx=4096 maxTokens", 4096L, discoveredLocal.getJSONObject(0).getLong("maxTokens"))
        assertEq("loopback maxOutputTokens <= maxTokens", true, discoveredLocal.getJSONObject(0).getLong("maxOutputTokens") <= 4096L)
        assertEq("zero context_length falls through to max_context_length", 16384L, discoveredLocal.getJSONObject(1).getLong("maxTokens"))
        assertEq("maxOutputTokens clamped to effective maxTokens", 16384L, discoveredLocal.getJSONObject(1).getLong("maxOutputTokens"))

        val clampedCat = CloudCodeHybridProxy.buildCatalogModelEntry("Small", "MODEL_PLACEHOLDER_M203", false, false, 4096L, 16384L, "Local", false)
        assertEq("catalog maxOutputTokens clamped <= maxTokens", 4096L, clampedCat.getLong("maxOutputTokens"))
    }

    @Throws(Exception::class)
    private fun testCatalogMaxOutputTokensLanguageServerCap() {
        val huge = CloudCodeHybridProxy.buildCatalogModelEntry("LiteLLM Huge", "MODEL_PLACEHOLDER_M210", true, true, 1048576L, 1048576L, "API Key", false)
        assertEq("huge ctx maxTokens stays 1048576", 1048576L, huge.getLong("maxTokens"))
        assertEq("huge maxOutputTokens capped at 32768", 32768L, huge.getLong("maxOutputTokens"))
        assertEq("catalog apiProvider avoids 256k Gemini clamp", "API_PROVIDER_GOOGLE_EVERGREEN", huge.getString("apiProvider"))
        assertEq("catalog modelProvider stays Google", "MODEL_PROVIDER_GOOGLE", huge.getString("modelProvider"))
        assertEq("huge: MaxTokenLimit fits ctx - maxOutputTokens", true, 1048576L - 40000L <= 1048576L - huge.getLong("maxOutputTokens"))

        val normal = CloudCodeHybridProxy.buildCatalogModelEntry("Sane", "MODEL_PLACEHOLDER_M211", false, true, 8192L, 4096L, "API Key", false)
        assertEq("8192/4096 maxOutputTokens unchanged", 4096L, normal.getLong("maxOutputTokens"))
        assertEq("8192/4096 maxTokens unchanged", 8192L, normal.getLong("maxTokens"))
        assertEq("sane apiProvider is EVERGREEN", "API_PROVIDER_GOOGLE_EVERGREEN", normal.getString("apiProvider"))

        val zeroOut = CloudCodeHybridProxy.buildCatalogModelEntry("ZeroOut", "MODEL_PLACEHOLDER_M212", false, true, 16384L, 0L, "API Key", false)
        assertEq("16384/0 falls back to 16384", 16384L, zeroOut.getLong("maxOutputTokens"))
        assertEq("16384/0 maxTokens unchanged", 16384L, zeroOut.getLong("maxTokens"))

        val orch = CloudCodeHybridProxy.buildCatalogModelEntry(
            "Orchestrator", "MODEL_PLACEHOLDER_M${AiProfileStore.BYOK_ORCHESTRATOR_SLOT}",
            true, true, 1048576L, 32768L, "Hybrid", false
        )
        assertEq("orchestrator maxOutputTokens == 32768", 32768L, orch.getLong("maxOutputTokens"))
        assertEq("orchestrator maxTokens stays 1048576", 1048576L, orch.getLong("maxTokens"))
        assertEq("orchestrator apiProvider avoids 256k Gemini clamp", "API_PROVIDER_GOOGLE_EVERGREEN", orch.getString("apiProvider"))
        assertEq("orchestrator modelProvider stays Google", "MODEL_PROVIDER_GOOGLE", orch.getString("modelProvider"))

        val src = Paths.get("app/src/main/kotlin/com/paragrav/ai/CloudCodeHybridProxy.kt")
        if (Files.isRegularFile(src)) {
            val text = String(Files.readAllBytes(src), StandardCharsets.UTF_8)
            val idx = text.indexOf("gemini-pro-orchestrator-hybrid")
            val orchRegion = if (idx >= 0) text.substring(idx, minOf(text.length, idx + 700)) else ""
            assertEq("orchestrator call site publishes 32768L", true, orchRegion.contains("32768L"))
        }

        val arr = JSONArray()
            .put(JSONObject().put("id", "litellm-1m").put("max_input_tokens", 1048576L).put("max_output_tokens", 1048576L))
            .put(JSONObject().put("id", "small-out").put("context_length", 8192L).put("max_output_tokens", 4096L))
        val discovered = JSONArray()
        AiModelManager.parseOpenAiOrAnthropicModelArray(arr, discovered, false, false, 0L)
        assertEq("profile 1M maxTokens stays 1048576", 1048576L, discovered.getJSONObject(0).getLong("maxTokens"))
        assertEq("profile 1M maxOutputTokens capped at 32768", 32768L, discovered.getJSONObject(0).getLong("maxOutputTokens"))
        assertEq("profile 8192/4096 maxOutputTokens unchanged", 4096L, discovered.getJSONObject(1).getLong("maxOutputTokens"))
    }

    @Throws(Exception::class)
    private fun testOutputLimitGuard() {
        assertEq("known cap gpt-4o", 16384, OutputLimitGuard.knownMaxOutputCap("gpt-4o"))
        assertEq("known cap gpt-4o prefixed", 16384, OutputLimitGuard.knownMaxOutputCap("openai/gpt-4o-2024-11-20"))
        assertEq("known cap claude-3-5", 8192, OutputLimitGuard.knownMaxOutputCap("claude-3-5-sonnet-20241022"))
        assertEq("known cap claude-opus-4-20250514", 32000, OutputLimitGuard.knownMaxOutputCap("claude-opus-4-20250514"))
        assertEq("known cap deepseek modern", 0, OutputLimitGuard.knownMaxOutputCap("deepseek/deepseek-v4.1-flash"))

        assertEq(
            "parse 400 max_tokens <= 16384",
            16384,
            OutputLimitGuard.parseMaxOutputTokensLimitError(
                400,
                "{\"error\":{\"message\":\"Invalid max_completion_tokens <= 16384\"}}",
                32768
            )
        )
        assertEq(
            "parse 422 fallback step-down",
            16384,
            OutputLimitGuard.parseMaxOutputTokensLimitError(
                422,
                "{\"error\":{\"message\":\"max_tokens is too high for this model\"}}",
                32768
            )
        )
        assertEq(
            "parse excludes required",
            0,
            OutputLimitGuard.parseMaxOutputTokensLimitError(
                400,
                "{\"error\":{\"message\":\"max_tokens is required\"}}",
                32768
            )
        )

        val retryReq = JSONObject()
            .put("request", JSONObject().put("contents", JSONArray()
                .put(JSONObject().put("role", "user").put("parts", JSONArray().put(JSONObject().put("text", "hi"))))
                .put(JSONObject().put("role", "user").put("parts", JSONArray().put(JSONObject().put(
                    "text",
                    "A response attempt was discarded because its combined reasoning and output exceeded the output token limit\nPlease keep your reasoning and response shorter\nRetries remaining: 3"
                ))))
            ).put("systemInstruction", JSONObject().put("parts", JSONArray().put(JSONObject().put("text", "SYS")))))
        val (isRetry, remaining) = OutputLimitGuard.detectOutputTokenLimitRetry(retryReq)
        assertEq("retry detected", true, isRetry)
        assertEq("retries remaining parsed", 3, remaining)

        val efforts = listOf("none", "low", "high", "max")
        assertEq("step down max with 3 retries -> high", "high", OutputLimitGuard.stepDownEffortForOutputRetry("max", 3, efforts))
        assertEq("step down high with 1 retry -> none", "none", OutputLimitGuard.stepDownEffortForOutputRetry("high", 1, efforts))

        val once = OutputLimitGuard.applyOutputLimitRecoveryReminder(retryReq)
        val twice = OutputLimitGuard.applyOutputLimitRecoveryReminder(once)
        val sysText = twice.optJSONObject("request").optJSONObject("systemInstruction")
            .optJSONArray("parts").optJSONObject(0).optString("text", "")
        assertEq(
            "recovery reminder idempotent",
            1,
            sysText.split(OutputLimitGuard.OUTPUT_LIMIT_RECOVERY_MARKER).size - 1
        )
    }

    @Throws(Exception::class)
    private fun testCapPublishedMaxOutputTokensHelper() {
        assertEq("cap 1M/1M -> 32768", 32768L, AiModelManager.capPublishedMaxOutputTokens(1048576L, 1048576L))
        assertEq("cap 65536/1048576 -> 32768 (2.5 Pro outputTokenLimit)", 32768L, AiModelManager.capPublishedMaxOutputTokens(65536L, 1048576L))
        assertEq("cap 100000/200000 -> 32768 (o4-mini template)", 32768L, AiModelManager.capPublishedMaxOutputTokens(100000L, 200000L))
        assertEq("cap 100000/1048576 -> 32768", 32768L, AiModelManager.capPublishedMaxOutputTokens(100000L, 1048576L))
        assertEq("cap 0/8192 -> 8192 (16384 fallback clamped by maxTokens)", 8192L, AiModelManager.capPublishedMaxOutputTokens(0L, 8192L))
        assertEq("cap 4096/8192 unchanged", 4096L, AiModelManager.capPublishedMaxOutputTokens(4096L, 8192L))
        assertEq("cap 16384/16384 unchanged", 16384L, AiModelManager.capPublishedMaxOutputTokens(16384L, 16384L))
        assertEq("cap <=0 falls back to 32768", 32768L, AiModelManager.capPublishedMaxOutputTokens(0L, 1048576L))
        assertEq("cap never exceeds small maxTokens", 4096L, AiModelManager.capPublishedMaxOutputTokens(1048576L, 4096L))
        assertEq("cap <=0 maxTokens falls back to 128000 floor", 32768L, AiModelManager.capPublishedMaxOutputTokens(1048576L, 0L))

        val mmSrc = Paths.get("app/src/main/kotlin/com/paragrav/ai/AiModelManager.kt")
        if (Files.isRegularFile(mmSrc)) {
            val text = String(Files.readAllBytes(mmSrc), StandardCharsets.UTF_8)
            assertEq("helper defined", true, text.contains("capPublishedMaxOutputTokens(maxOutputTokens: Long, maxTokens: Long)"))
            assertEq("gateway entry uses helper", true, text.contains("entry.put(\"maxOutputTokens\", capPublishedMaxOutputTokens("))
            assertEq("gemini discovery uses helper", true, text.contains("mObj.put(\"maxOutputTokens\", capPublishedMaxOutputTokens("))
            assertEq("genai list uses helper", true, text.contains("item.put(\"outputTokenLimit\", capPublishedMaxOutputTokens("))
            assertEq("makeModel template uses helper", true, text.contains("m.put(\"maxOutputTokens\", capPublishedMaxOutputTokens("))
            assertEq("no raw outputTokenLimit publish left", false, text.contains("mObj.put(\"maxOutputTokens\", item.optLong(\"outputTokenLimit\""))
        }
    }

    @Throws(Exception::class)
    private fun testPostEnsureLoadedContextRefreshAndAdaptive400Retry() {
        val liveCtx = AtomicInteger(0)
        val capturedBodies = Collections.synchronizedList(ArrayList<String>())
        val requestCounter = AtomicInteger(0)
        val return400First = AtomicBoolean(false)

        ServerSocket(0, 16, InetAddress.getByName("127.0.0.1")).use { ss ->
            val port = ss.localPort
            val server = Thread {
                for (handled in 0 until 5) {
                    try {
                        ss.accept().use { s ->
                            s.soTimeout = 3000
                            val streamIn = BufferedInputStream(s.getInputStream())
                            var contentLen = 0
                            val hdrs = StringBuilder()
                            while (true) {
                                val b = streamIn.read()
                                if (b == -1) break
                                hdrs.append(b.toChar())
                                if (hdrs.length >= 4 && hdrs.substring(hdrs.length - 4) == "\r\n\r\n") break
                            }
                            for (line in hdrs.toString().split("\r\n")) {
                                if (line.lowercase(Locale.US).startsWith("content-length:")) {
                                    contentLen = line.substring(15).trim().toInt()
                                }
                            }
                            val bodyBytes = ByteArray(contentLen)
                            var read = 0
                            while (read < contentLen) {
                                val n = streamIn.read(bodyBytes, read, contentLen - read)
                                if (n < 0) break
                                read += n
                            }
                            capturedBodies.add(String(bodyBytes, StandardCharsets.UTF_8))
                            val reqNum = requestCounter.incrementAndGet()
                            val out = s.getOutputStream()
                            if (return400First.getAndSet(false)) {
                                val err = "{\"error\":{\"code\":400,\"type\":\"exceed_context_size_error\"," +
                                    "\"message\":\"request (5400 tokens) exceeds the available context size (4096 tokens)\"," +
                                    "\"n_prompt_tokens\":5400,\"n_ctx\":4096}}"
                                val eb = err.toByteArray(StandardCharsets.UTF_8)
                                out.write(("HTTP/1.1 400 Bad Request\r\nContent-Type: application/json\r\nContent-Length: ${eb.size}\r\nConnection: close\r\n\r\n").toByteArray(StandardCharsets.UTF_8))
                                out.write(eb)
                            } else {
                                val ok = "{\"id\":\"chat-$reqNum\",\"choices\":[{\"index\":0," +
                                    "\"message\":{\"role\":\"assistant\",\"content\":\"ok-$reqNum\"}," +
                                    "\"finish_reason\":\"stop\"}]}"
                                val ob = ok.toByteArray(StandardCharsets.UTF_8)
                                out.write(("HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: ${ob.size}\r\nConnection: close\r\n\r\n").toByteArray(StandardCharsets.UTF_8))
                                out.write(ob)
                            }
                            out.flush()
                        }
                    } catch (_: Exception) {
                        break
                    }
                }
            }
            server.isDaemon = true
            server.start()

            CloudCodeHybridProxy.setLocalModelLoader(object : CloudCodeHybridProxy.LocalModelLoader {
                override fun ensureLoaded(context: Context?, modelId: String?, timeoutMs: Int): Boolean {
                    liveCtx.set(4096)
                    return true
                }

                override fun getEffectiveContextTokens(modelId: String?): Int = liveCtx.get()
            })

            try {
                val staleRawProfile = JSONObject()
                    .put("id", "local-huggingface")
                    .put("name", "Local")
                    .put("providerId", "custom")
                    .put("baseUrl", "http://127.0.0.1:$port/v1")
                    .put("wireProtocol", "openai")
                    .put("enabled", true)
                    .put("models", JSONArray().put(JSONObject().put("modelId", "qwen3-1.7b").put("enabled", true).put("maxTokens", 16384L)))
                val staleSpec = AiProfileStore.ProfileSpec(
                    "local-huggingface", "Local", "custom", "",
                    "http://127.0.0.1:$port/v1", "openai", true, 0, false,
                    Collections.singletonList("qwen3-1.7b"),
                    Collections.singletonList("qwen3-1.7b"),
                    Collections.emptyList(), staleRawProfile
                )

                val hugePrompt = StringBuilder()
                for (i in 0 until 400) {
                    hugePrompt.append("Large workspace context line ").append(i).append(" lorem ipsum dolor sit amet.\n")
                }
                val geminiReq = JSONObject()
                    .put("systemInstruction", JSONObject().put("parts", JSONArray().put(JSONObject().put("text", "<identity>Local</identity><skills>$hugePrompt</skills>"))))
                    .put("generationConfig", JSONObject().put("maxOutputTokens", 8192))
                    .put(
                        "contents",
                        JSONArray()
                            .put(JSONObject().put("role", "user").put("parts", JSONArray().put(JSONObject().put("text", "Old turn $hugePrompt"))))
                            .put(JSONObject().put("role", "model").put("parts", JSONArray().put(JSONObject().put("text", "Old reply $hugePrompt"))))
                            .put(JSONObject().put("role", "user").put("parts", JSONArray().put(JSONObject().put("text", "Latest local ping"))))
                    )

                val out1 = ByteArrayOutputStream()
                val r1 = CloudCodeHybridProxy.executeByokAttempt(
                    null, staleSpec, "qwen3-1.7b", "", geminiReq, false, 60_000L,
                    CloudCodeHybridProxy.CommitTrackingOutputStream(out1), null, null, null
                )
                assertEq("post-ensureLoaded live ctx attempt succeeded", CloudCodeHybridProxy.AttemptOutcome.SUCCEEDED, r1.outcome)
                val sent1 = JSONObject(capturedBodies[0])
                assertEq("max_tokens clamped below live 4096 (not stale 16384)", true, sent1.getInt("max_tokens") < 4096)
                assertEq("skills stripped by defense-in-depth local-huggingface compaction", false, capturedBodies[0].contains("<skills>"))

                return400First.set(true)
                val beforeCount = capturedBodies.size
                val out2 = ByteArrayOutputStream()
                val r2 = CloudCodeHybridProxy.executeByokAttempt(
                    null, staleSpec, "qwen3-1.7b", "", geminiReq, false, 60_000L,
                    CloudCodeHybridProxy.CommitTrackingOutputStream(out2), null, null, null
                )
                assertEq("adaptive retry after HTTP 400 context overflow succeeded", CloudCodeHybridProxy.AttemptOutcome.SUCCEEDED, r2.outcome)
                assertEq("exactly 2 HTTP requests sent (1 failed 400 + 1 tighter retry)", beforeCount + 2, capturedBodies.size)
                val retrySent = JSONObject(capturedBodies[capturedBodies.size - 1])
                assertEq("retry request compacted tighter than 4096 ctx", true, retrySent.getInt("max_tokens") < 3200)

                return400First.set(true)
                val beforePure = capturedBodies.size
                val pureReq = JSONObject()
                    .put("model", "qwen3-1.7b")
                    .put("max_tokens", 8192)
                    .put(
                        "messages",
                        JSONArray()
                            .put(JSONObject().put("role", "system").put("content", "<identity>Pure</identity><skills>$hugePrompt</skills>"))
                            .put(JSONObject().put("role", "user").put("content", "Old $hugePrompt"))
                            .put(JSONObject().put("role", "assistant").put("content", "Reply $hugePrompt"))
                            .put(JSONObject().put("role", "user").put("content", "Final pure ping"))
                    )
                val rPure = AiModelManager.attemptOpenAiChat(
                    null, staleSpec, pureReq, 60_000L,
                    CloudCodeHybridProxy.CommitTrackingOutputStream(ByteArrayOutputStream())
                )
                assertEq("Pure BYOK local-huggingface adaptive retry succeeded", AiModelManager.AttemptOutcome.SUCCEEDED, rPure.outcome)
                assertEq("Pure BYOK sent 2 requests (400 + tightened retry)", beforePure + 2, capturedBodies.size)
                assertEq("Pure BYOK ran Stage C compaction (stripped skills + trimmed old turn)", false, capturedBodies[beforePure].contains("<skills>"))
            } finally {
                CloudCodeHybridProxy.setLocalModelLoader(null)
            }
        }
    }

    @Throws(Exception::class)
    private fun testCountTokensBase64StripAndLocalCompactedScaling() {
        val b64 = "A".repeat(220_000)
        val hugeSkills = StringBuilder()
        for (i in 0 until 600) {
            hugeSkills.append("Skill ").append(i).append(": detailed description text here.\n")
        }
        val req = JSONObject()
            .put("model", "agy-byok::local-huggingface::qwen3-1.7b")
            .put(
                "request",
                JSONObject()
                    .put("systemInstruction", JSONObject().put("parts", JSONArray().put(JSONObject().put("text", "<identity>Hi</identity><skills>$hugeSkills</skills>"))))
                    .put(
                        "tools",
                        JSONArray().put(
                            JSONObject().put(
                                "functionDeclarations",
                                JSONArray().put(JSONObject().put("name", "big_tool").put("description", hugeSkills.toString()))
                            )
                        )
                    )
                    .put(
                        "contents",
                        JSONArray().put(
                            JSONObject().put("role", "user").put(
                                "parts",
                                JSONArray()
                                    .put(JSONObject().put("text", "Describe this screenshot"))
                                    .put(JSONObject().put("inlineData", JSONObject().put("mimeType", "image/png").put("data", b64)))
                            )
                        )
                    )
            )

        val localCount = CloudCodeHybridProxy.estimateByokCountTokens(null, "agy-byok::local-huggingface::qwen3-1.7b", req)
        assertEq("local countTokens strips base64 and scales compacted schemas (< 8192): $localCount", true, localCount in 251..5999)

        val cloudCount = CloudCodeHybridProxy.estimateByokCountTokens(null, "agy-byok::cloud-1::gpt-4.1", req)
        assertEq("cloud countTokens ignores 220KB base64 (far below 55000): $cloudCount", true, cloudCount in 251..24999)
    }

    @Throws(Exception::class)
    private fun testPureByokCatalogFloorAndCapabilitiesSyncGuard() {
        val rawProf = JSONObject()
            .put("id", "local-huggingface")
            .put("name", "Local")
            .put("providerId", "custom")
            .put("baseUrl", "http://127.0.0.1:45272/v1")
            .put("wireProtocol", "openai")
            .put("enabled", true)
            .put(
                "models",
                JSONArray().put(
                    JSONObject().put("modelId", "qwen3-1.7b").put("displayName", "Qwen3 1.7B")
                        .put("enabled", true).put("maxTokens", 8192L)
                )
            )
        val spec = AiProfileStore.ProfileSpec(
            "local-huggingface", "Local", "custom", "",
            "http://127.0.0.1:45272/v1", "openai", true, 0, false,
            Collections.singletonList("qwen3-1.7b"),
            Collections.singletonList("qwen3-1.7b"),
            Collections.emptyList(), rawProf
        )
        val modelList = JSONArray()
        AiModelManager.appendProfileModels(modelList, spec, true)
        assertEq("appendProfileModels emitted 1 model", 1, modelList.length())
        assertEq("appendProfileModels floors local-huggingface maxTokens to 131072", 131072L, modelList.getJSONObject(0).getLong("maxTokens"))

        val profModels = JSONArray().put(JSONObject().put("modelId", "qwen3-1.7b").put("maxTokens", 8192L))
        val discoveredTrain = JSONArray()
        AiModelManager.parseOpenAiOrAnthropicModelArray(
            JSONArray().put(JSONObject().put("id", "qwen3-1.7b").put("meta", JSONObject().put("n_ctx_train", 32768L))),
            discoveredTrain, false, true, 0L
        )
        val byIdTrain = HashMap<String, JSONObject>()
        byIdTrain["qwen3-1.7b"] = discoveredTrain.getJSONObject(0)
        AiModelManager.applyCapabilitiesToModelsArray(profModels, byIdTrain, true)
        assertEq("managed local maxTokens NOT overwritten by meta.n_ctx_train", 8192L, profModels.getJSONObject(0).getLong("maxTokens"))

        val discoveredLive = JSONArray()
        AiModelManager.parseOpenAiOrAnthropicModelArray(
            JSONArray().put(JSONObject().put("id", "qwen3-1.7b").put("meta", JSONObject().put("n_ctx_train", 32768L))),
            discoveredLive, false, true, 6144L
        )
        val byIdLive = HashMap<String, JSONObject>()
        byIdLive["qwen3-1.7b"] = discoveredLive.getJSONObject(0)
        AiModelManager.applyCapabilitiesToModelsArray(profModels, byIdLive, true)
        assertEq("managed local maxTokens updated from live /props n_ctx", 6144L, profModels.getJSONObject(0).getLong("maxTokens"))
    }

    private fun testBoundedGatewayExecutor() {
        val pool = SystemGatewayServer.createBoundedExecutor()
        try {
            assertEq("gateway executor maxPoolSize bounded <= 32", true, pool.maximumPoolSize <= 32)
            assertEq("gateway executor corePoolSize >= 1", true, pool.corePoolSize >= 1)
            assertEq("gateway executor queue bounded", true, pool.queue.remainingCapacity() <= 64)
        } finally {
            pool.shutdownNow()
        }
    }

    private fun testOAuthRefreshStatusAndOrchestratorV242() {
        // 1. Distinguish definitive OAuth revocation (401) from transient network/5xx refresh failure (503)
        assertEq(
            "AuthRequiredException maps to HTTP 401",
            401,
            CloudCodeHybridProxy.resolveAccessTokenFailureStatus(true),
        )
        assertEq(
            "transient OAuth refresh failure maps to HTTP 503 (never spurious 401)",
            503,
            CloudCodeHybridProxy.resolveAccessTokenFailureStatus(false),
        )

        // 2. Concurrent 401 refresh dedup: reuse fresh cached token already rotated by sibling thread
        val now = 1_800_000_000_000L
        assertEq(
            "reuses newly refreshed cached token when != rejectedToken",
            true,
            CloudCodeHybridProxy.shouldReuseCachedTokenOnForceRefresh("tok-new", now + 3_600_000L, now, "tok-old"),
        )
        assertEq(
            "does NOT reuse token that was itself rejected with 401",
            false,
            CloudCodeHybridProxy.shouldReuseCachedTokenOnForceRefresh("tok-old", now + 3_600_000L, now, "tok-old"),
        )
        assertEq(
            "does NOT reuse nearly-expired token within 60s refresh margin",
            false,
            CloudCodeHybridProxy.shouldReuseCachedTokenOnForceRefresh("tok-new", now + 30_000L, now, "tok-old"),
        )
        assertEq(
            "does NOT reuse when rejectedToken is null/empty",
            false,
            CloudCodeHybridProxy.shouldReuseCachedTokenOnForceRefresh("tok-new", now + 3_600_000L, now, null),
        )

        // 3. v2.42.0 orchestrator fallback supports coordinator and versioned orchestrator keys
        CloudCodeHybridProxy.setOrchestratorStateForTest(false, false, "agy-byok::auto::claude-sonnet-4-6")
        assertEq(
            "gemini-pro-orchestrator falls back when no native orchestrator",
            "agy-byok::auto::claude-sonnet-4-6",
            CloudCodeHybridProxy.resolveEffectiveOrchestratorModel("gemini-pro-orchestrator", false),
        )
        assertEq(
            "gemini-pro-coordinator falls back when no native orchestrator",
            "agy-byok::auto::claude-sonnet-4-6",
            CloudCodeHybridProxy.resolveEffectiveOrchestratorModel("gemini-pro-coordinator", false),
        )
        assertEq(
            "gemini-pro-orchestrator-v2 falls back when no native orchestrator",
            "agy-byok::auto::claude-sonnet-4-6",
            CloudCodeHybridProxy.resolveEffectiveOrchestratorModel("gemini-pro-orchestrator-v2", false),
        )
        CloudCodeHybridProxy.setOrchestratorStateForTest(false, true, "agy-byok::auto::claude-sonnet-4-6")
        assertEq(
            "native orchestrator preserved when enabled",
            "gemini-pro-coordinator",
            CloudCodeHybridProxy.resolveEffectiveOrchestratorModel("gemini-pro-coordinator", false),
        )
        CloudCodeHybridProxy.setOrchestratorStateForTest(false, false, null)
    }

    @Throws(Exception::class)
    private fun testPostForceRefreshUserStatusHttp() {
        assertEq("invalid port returns false", false, CloudCodeHybridProxy.postForceRefreshUserStatusHttp(0, "csrf-1"))
        assertEq("blank csrf returns false", false, CloudCodeHybridProxy.postForceRefreshUserStatusHttp(45257, ""))

        val receivedReq = java.util.concurrent.atomic.AtomicReference<String>("")
        val statusToSend = AtomicInteger(200)
        val server = ServerSocket(0, 4, InetAddress.getByName("127.0.0.1"))
        val port = server.localPort
        val running = AtomicBoolean(true)
        val srvThread = Thread {
            while (running.get()) {
                val sock = try {
                    server.accept()
                } catch (_: Exception) {
                    break
                }
                try {
                    sock.soTimeout = 3000
                    val inp = sock.getInputStream()
                    val buf = ByteArrayOutputStream()
                    val tmp = ByteArray(1024)
                    var headerEnd = -1
                    var contentLen = 0
                    while (true) {
                        val n = inp.read(tmp)
                        if (n <= 0) break
                        buf.write(tmp, 0, n)
                        val cur = buf.toString(StandardCharsets.UTF_8.name())
                        if (headerEnd < 0) {
                            val idx = cur.indexOf("\r\n\r\n")
                            if (idx >= 0) {
                                headerEnd = idx + 4
                                val clMatch = Regex("(?i)content-length:\\s*(\\d+)").find(cur.substring(0, idx))
                                contentLen = clMatch?.groupValues?.get(1)?.toIntOrNull() ?: 0
                            }
                        }
                        if (headerEnd >= 0 && buf.size() >= headerEnd + contentLen) {
                            break
                        }
                    }
                    receivedReq.set(buf.toString(StandardCharsets.UTF_8.name()))
                    val code = statusToSend.get()
                    val body = """{"userStatus":{}}"""
                    val resp = "HTTP/1.1 $code OK\r\nContent-Type: application/json\r\nContent-Length: ${body.length}\r\nConnection: close\r\n\r\n$body"
                    sock.getOutputStream().write(resp.toByteArray(StandardCharsets.UTF_8))
                    sock.getOutputStream().flush()
                } catch (_: Exception) {
                } finally {
                    try { sock.close() } catch (_: Exception) {}
                }
            }
        }
        srvThread.isDaemon = true
        srvThread.start()
        try {
            val ok200 = CloudCodeHybridProxy.postForceRefreshUserStatusHttp(port, "csrf-byok-live")
            assertEq("postForceRefreshUserStatusHttp returns true on HTTP 200", true, ok200)
            val reqText = receivedReq.get()
            assertEq("posts to LanguageServerService/GetUserStatus", true, reqText.startsWith("POST /exa.language_server_pb.LanguageServerService/GetUserStatus HTTP/1.1"))
            assertEq("sends CSRF header", true, reqText.lowercase(Locale.US).contains("x-codeium-csrf-token: csrf-byok-live"))
            assertEq("sends forceRefresh:true JSON body", true, reqText.contains("""{"forceRefresh":true}"""))

            statusToSend.set(500)
            val ok500 = CloudCodeHybridProxy.postForceRefreshUserStatusHttp(port, "csrf-byok-live")
            assertEq("postForceRefreshUserStatusHttp returns false on HTTP 500", false, ok500)
        } finally {
            running.set(false)
            try { server.close() } catch (_: Exception) {}
        }
    }

    @Throws(Exception::class)
    private fun testUniversalReasoningEffortDiscovery() {
        fun effortsOf(discovered: JSONArray, idx: Int): String {
            val arr = discovered.optJSONObject(idx)?.optJSONArray("supportedEfforts") ?: return "<missing>"
            val out = ArrayList<String>()
            for (j in 0 until arr.length()) out.add(arr.optString(j, ""))
            return out.joinToString(",")
        }
        fun discoveredFor(body: String, isAnthropic: Boolean = false, isLoopback: Boolean = false): JSONArray {
            val disc = JSONArray()
            AiModelManager.parseOpenAiOrAnthropicModelArray(JSONArray(body), disc, isAnthropic, isLoopback, 0L)
            return disc
        }

        // CommandCode live schema: reasoningEfforts camelCase, "off" -> "none".
        val cc = discoveredFor("""[{"id":"claude-sonnet-5-6","name":"Claude Sonnet 5.6","type":"chat","reasoningEfforts":["low","medium","high","xhigh","max"]},{"id":"deepseek/deepseek-v4-pro","name":"DeepSeek V4 Pro","type":"chat","reasoningEfforts":["off","high","max"]},{"id":"amazon/ergo-1.0","name":"Ergo 1.0","type":"chat","reasoningEfforts":null}]""")
        assertEq("cc parsed count", 3, cc.length())
        assertEq("cc sonnet efforts", "low,medium,high,xhigh,max", effortsOf(cc, 0))
        assertEq("cc sonnet default", "medium", cc.optJSONObject(0)!!.optString("defaultEffort", ""))
        assertEq("cc sonnet thinking", true, cc.optJSONObject(0)!!.optBoolean("supportsThinking", false))
        assertEq("cc v4pro efforts", "none,high,max", effortsOf(cc, 1))
        assertEq("cc v4pro default", "high", cc.optJSONObject(1)!!.optString("defaultEffort", ""))
        assertEq("cc ergo efforts empty", "", effortsOf(cc, 2))
        assertEq("cc ergo default empty", "", cc.optJSONObject(2)!!.optString("defaultEffort", ""))
        assertEq("cc ergo thinking false", false, cc.optJSONObject(2)!!.optBoolean("supportsThinking", true))

        // OpenRouter: supported_parameters declares reasoning, no explicit list -> fallback.
        val orDisc = discoveredFor("""[{"id":"openai/o3","type":"chat","supported_parameters":["reasoning","reasoning_effort"]}]""")
        assertEq("or efforts", "low,medium,high", effortsOf(orDisc, 0))
        assertEq("or default", "medium", orDisc.optJSONObject(0)!!.optString("defaultEffort", ""))

        // Bare OpenAI -> LMH; bare Anthropic -> none+LMH.
        val bareOai = discoveredFor("""[{"id":"gpt-5.2","type":"chat"}]""")
        assertEq("bare gpt-5.2 efforts", "low,medium,high", effortsOf(bareOai, 0))
        assertEq("bare gpt-5.2 thinking", true, bareOai.optJSONObject(0)!!.optBoolean("supportsThinking", false))
        val bareAnth = discoveredFor("""[{"id":"claude-sonnet-4-5-20250929","type":"chat"}]""", isAnthropic = true)
        assertEq("bare anthropic efforts", "none,low,medium,high", effortsOf(bareAnth, 0))
        assertEq("bare anthropic default", "medium", bareAnth.optJSONObject(0)!!.optString("defaultEffort", ""))

        // Custom schema variants.
        val c1 = discoveredFor("""[{"id":"custom-a","type":"chat","effortLevels":["low","high"]}]""")
        assertEq("effortLevels", "low,high", effortsOf(c1, 0))
        val c2 = discoveredFor("""[{"id":"custom-b","type":"chat","reasoning_efforts":["medium","max"]}]""")
        assertEq("reasoning_efforts", "medium,max", effortsOf(c2, 0))
        val c3 = discoveredFor("""[{"id":"custom-c","type":"chat","thinking":{"efforts":["low","medium"]}}]""")
        assertEq("thinking.efforts", "low,medium", effortsOf(c3, 0))
        val c4 = discoveredFor("""[{"id":"custom-d","type":"chat","supportedEfforts":[{"id":"low"},{"id":"high"}]}]""")
        assertEq("object effort items", "low,high", effortsOf(c4, 0))

        // Explicitly disabled reasoning never gets a fabricated fallback.
        val d1 = discoveredFor("""[{"id":"o3","type":"chat","capabilities":{"reasoning":false}}]""")
        assertEq("disabled bool efforts empty", "", effortsOf(d1, 0))
        assertEq("disabled bool thinking false", false, d1.optJSONObject(0)!!.optBoolean("supportsThinking", true))
        val d2 = discoveredFor("""[{"id":"o3","type":"chat","capabilities":{"reasoning":{"supported":false}}}]""")
        assertEq("disabled supported=false efforts empty", "", effortsOf(d2, 0))
        assertEq("disabled supported=false thinking false", false, d2.optJSONObject(0)!!.optBoolean("supportsThinking", true))

        // Loopback models never receive synthetic efforts.
        val lb = discoveredFor("""[{"id":"o3","type":"chat"}]""", isLoopback = true)
        assertEq("loopback efforts empty", "", effortsOf(lb, 0))

        // applyCapabilitiesToModelsArray copies efforts/defaultEffort onto saved profiles.
        val profModels = JSONArray().put(
            JSONObject().put("modelId", "deepseek/deepseek-v4.1-flash").put("displayName", "DeepSeek V4.1 Flash")
                .put("enabled", true).put("supportedEfforts", JSONArray())
        )
        val byId = HashMap<String, JSONObject>()
        byId["deepseek/deepseek-v4.1-flash"] = JSONObject()
            .put("modelId", "deepseek/deepseek-v4.1-flash")
            .put("supportsThinking", true)
            .put("supportedEfforts", JSONArray().put("none").put("low").put("high").put("max"))
            .put("defaultEffort", "high")
        val changed = AiModelManager.applyCapabilitiesToModelsArray(profModels, byId, false)
        assertEq("applyCapabilities changed", true, changed)
        val pm0 = profModels.optJSONObject(0)!!
        val pmEfforts = ArrayList<String>()
        val pmArr = pm0.optJSONArray("supportedEfforts") ?: JSONArray()
        for (j in 0 until pmArr.length()) pmEfforts.add(pmArr.optString(j, ""))
        assertEq("applyCapabilities efforts", "none,low,high,max", pmEfforts.joinToString(","))
        assertEq("applyCapabilities default", "high", pm0.optString("defaultEffort", ""))
    }

    @Test
    @Throws(Exception::class)
    fun runSuite() {
        passed = 0
        testByokModelKeys()
        testSchemaTypeNormalization()
        testAuthorizationHeaderPreservation()
        testProxyEpochAndProjectHelpers()
        testExtractedWebBundleCheck()
        testOpenAiFunctionResponseUnderModelRole()
        testStreamingTimeoutAndKeepAliveHelpers()
        testChunkedStreamCleanAndMidStreamAbort()
        testPureByokAndTranslatorChunkedFramingAndMetrics()
        testPostSetCloudCodeUrlCertificatePinning()
        testPreHeaderRetryAndCancelWatcher()
        testDirectCloudCodeBypassGate()
        testRuntimeCloudCodeUrlTransitions()
        testSerializedTransitionAndRestartFallback()
        testStrictOAuthPassthroughContract()
        testGunzipDecompressionBombCapAndHttp413()
        testStrictOAuthOrchestratorStateIsolation()
        testCatalogExhaustedOrchestratorQuota()
        testLocalModelCatalogEntryAndThinkingBudget()
        testLoopbackContextDetectionAndModelParsing()
        testLocalModelLoaderHook()
        testLocalModelLoaderRequestGuardAndErrorJsonEscaping()
        testHardenedLoopbackUrlVisionAndContextClamping()
        testPostEnsureLoadedContextRefreshAndAdaptive400Retry()
        testCountTokensBase64StripAndLocalCompactedScaling()
        testPureByokCatalogFloorAndCapabilitiesSyncGuard()
        testCatalogMaxOutputTokensLanguageServerCap()
        testCapPublishedMaxOutputTokensHelper()
        testOutputLimitGuard()
        testBoundedGatewayExecutor()
        testOAuthRefreshStatusAndOrchestratorV242()
        testPostForceRefreshUserStatusHttp()
        testUniversalReasoningEffortDiscovery()
        println("HybridProxyTest: $passed assertions passed.")
    }

    companion object {
        // Ephemeral self-signed localhost test fixtures (SAN: DNS:localhost, IP:127.0.0.1, password: "testpass")
        private const val TEST_PINNED_CERT_PEM_B64 =
            "LS0tLS1CRUdJTiBDRVJUSUZJQ0FURS0tLS0tCk1JSURMekNDQWhlZ0F3SUJBZ0lJRXVxaEVlc1kwU2d3RFFZSktvWklodmNOQVFFTEJRQXdOekVQTUEwR0ExVUUNCkN4TUdVR2x1Ym1Wa01SQXdEZ1lEVlFRS0V3ZEJaM2xVWlhOME1SSXdFQVlEVlFRREV3bHNiMk5oYkdodmMzUXcNCklCY05NakF3TVRBeE1UTTFPRE0zV2hnUE1qRXdNakF5TWpBeE16VTRNemRhTURjeER6QU5CZ05WQkFzVEJsQnANCmJtNWxaREVRTUE0R0ExVUVDaE1IUVdkNVZHVnpkREVTTUJBR0ExVUVBeE1KYkc5allXeG9iM04wTUlJQklqQU4NCkJna3Foa2lHOXcwQkFRRUZBQU9DQVE4QU1JSUJDZ0tDQVFFQXI3U3A3UUt5c2FMU1RlK04yZFY3TEhBU0pCQU8NCmJWZnlzdDNqYkpYMWFkYzNpT21taVJJdG1MSWpRNGY3ZGhvZithUUFCeEJ2UXVuS0kxQnNTMGtNSDRhMmQyRjANCktud1c4VXVuUGROdnRIYmxNejlMRlR2dzB4bDBRVjN1Z2NkYVdFTjB0WXZHbE80bXBjOXp5ZTZHQkVhaUhiMjgNCm4zcFRtUlRuOTcyYWlaZWM2cWZkcWZCVnFoM1FRVVdVTUYrckFVSDFkRlY3RE8vVERSaEU2L0g2RWVra21qc1ENCk9DMkdkQyttLzJ1cUtqZk41NEN0ejQ2S3d0MkZkRFI1OVhJT1Jab08vRXVvejNCOThmM2lCTFl3dFpNYndubWUNCnpLVHBrN3NnRTlqVFV5M0pjMFlBc00vUlpnNGhwZTNmRUNkZ0pTSDMwNHFZdG1EL0RMOFh6Wmhlb1FJREFRQUINCm96MHdPekFkQmdOVkhRNEVGZ1FVRkczTWZ2aU52anArNG8yeFBvZFlJMGJHTThzd0dnWURWUjBSQkJNd0VZSUoNCmJHOWpZV3hvYjNOMGh3Ui9BQUFCTUEwR0NTcUdTSWIzRFFFQkN3VUFBNElCQVFBUUJrbEZrUTRWZnNoOENYWm8NCmxZb3BDZ0ZXK1ZoWit1T1pkemJZZXhiUTZPTGFoVFo4RDF4NENiWVFRckZ1dVBHeUx2TXVDRUhiNUhUV1E1alYNCk5PVjFyRjE5c0Z2MEtUTTdSbnNJeGdGbkxtRDBiR2pKVXlNdHprRDVjMndVVmZWcUN5bmpzOVN0Z1VOT1dyVUYNClZNbUxDcm4wNmh0VGFIc2NwRmtwN01udDUvWWtEUkRyNGoxYVdjbmNlWmlYbG5zRVdaV0tLWXRKdDRWNlhzZU0NCmJwZlB1OE5Mc3o2VENuRUgyYkI4bE1MYnZWVm90dENZWjJLUXZRNjB4SEJicTNCeGZtV3BYbnYyMUNvRXhvSWUNCkwyZUZERnZYLzV3RnVITFRpTU9aRW8zR0FDbGIxTVRyNGMwMUMwbFRaUzVnZlBMMzVQTGt3ZURiR25PSlBHQUQNClpNMGUKLS0tLS1FTkQgQ0VSVElGSUNBVEUtLS0tLQo="

        private const val TEST_PINNED_P12_B64 =
            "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"

        private const val TEST_UNTRUSTED_P12_B64 =
            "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"

        @JvmStatic
        @Throws(Exception::class)
        fun main(args: Array<String>) {
            HybridProxyTest().runSuite()
        }
    }
}

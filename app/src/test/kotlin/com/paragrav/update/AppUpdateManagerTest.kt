package com.paragrav.update

import com.paragrav.util.Sha256
import org.json.JSONObject
import org.junit.Test
import java.io.BufferedReader
import java.io.File
import java.io.InputStreamReader
import java.net.InetAddress
import java.net.ServerSocket
import java.nio.charset.StandardCharsets
import java.nio.file.Files
import java.util.Locale
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicInteger

/**
 * Dual-path pure-JVM + JUnit 4 unit & loopback HTTP integration tests for
 * [AppUpdateManager] covering SemVer comparison, GitHub URL allowlisting,
 * release/APK selection, SHA256SUMS.txt parsing, ETag 304 caching, HTTP 206
 * resumable downloads, transient retry, tamper rejection, and package verification.
 */
class AppUpdateManagerTest {

    private var passed = 0

    private fun assertTrue(label: String, cond: Boolean) {
        if (!cond) throw AssertionError("$label: expected true")
        passed++
    }

    private fun assertFalse(label: String, cond: Boolean) {
        if (cond) throw AssertionError("$label: expected false")
        passed++
    }

    private fun assertEq(label: String, expected: Any?, actual: Any?) {
        if (expected != actual) {
            throw AssertionError("$label: expected <$expected>, actual <$actual>")
        }
        passed++
    }

    private class MemoryPrefs : AppUpdateManager.PrefsBackend {
        private var autoCheck = true
        private var includePrereleases = false
        private var lastCheckAtMs = 0L
        private var etagUrl: String? = null
        private var etagValue: String? = null
        private var etagBody: String? = null

        override fun getAutoCheck(): Boolean = autoCheck
        override fun setAutoCheck(value: Boolean) {
            autoCheck = value
        }

        override fun getIncludePrereleases(): Boolean = includePrereleases
        override fun setIncludePrereleases(value: Boolean) {
            includePrereleases = value
        }

        override fun getLastCheckAtMs(): Long = lastCheckAtMs
        override fun setLastCheckAtMs(ms: Long) {
            lastCheckAtMs = ms
        }

        override fun getCachedEtag(url: String): String? = if (etagUrl == url) etagValue else null
        override fun getCachedBody(url: String): String? = if (etagUrl == url) etagBody else null
        override fun saveEtagCache(url: String, etag: String, body: String) {
            etagUrl = url
            etagValue = etag
            etagBody = body
        }

        override fun clearEtagCache() {
            etagUrl = null
            etagValue = null
            etagBody = null
        }
    }

    private fun testSemVerAndVersionNormalization() {
        assertEq("strip v prefix", "1.2.3", AppUpdateManager.normalizeVersion("v1.2.3"))
        assertEq("strip uppercase V prefix", "2.0.0-rc.1", AppUpdateManager.normalizeVersion("V2.0.0-rc.1"))
        assertEq("preserve plain version", "1.0.0", AppUpdateManager.normalizeVersion("1.0.0"))

        assertTrue("1.10.0 > 1.9.0 (numeric)", AppUpdateManager.isNewerVersion("1.10.0", "1.9.0"))
        assertTrue("1.0.1 > 1.0.0", AppUpdateManager.isNewerVersion("v1.0.1", "1.0.0"))
        assertTrue("2.0.0 > 1.9.9", AppUpdateManager.isNewerVersion("2.0.0", "1.9.9"))
        assertFalse("equal version not newer", AppUpdateManager.isNewerVersion("1.0.0", "1.0.0"))
        assertFalse("older version not newer", AppUpdateManager.isNewerVersion("1.0.0", "1.1.0"))

        assertTrue("stable outranks prerelease of same core", AppUpdateManager.isNewerVersion("1.2.0", "1.2.0-rc.1"))
        assertFalse("prerelease does not outrank stable", AppUpdateManager.isNewerVersion("1.2.0-rc.1", "1.2.0"))
        assertTrue("rc.10 > rc.2", AppUpdateManager.isNewerVersion("1.2.0-rc.10", "1.2.0-rc.2"))
        assertTrue("rc.1 > beta.9", AppUpdateManager.isNewerVersion("1.2.0-rc.1", "1.2.0-beta.9"))
        assertFalse("null latest returns false", AppUpdateManager.isNewerVersion(null, "1.0.0"))
    }

    private fun testGitHubUrlAllowlistAndApkRegex() {
        assertTrue(
            "api.github.com allowed",
            AppUpdateManager.isAllowedGitHubUrl("https://api.github.com/repos/Comzvy/Paragrav/releases/latest"),
        )
        assertTrue(
            "github.com release download allowed",
            AppUpdateManager.isAllowedGitHubUrl("https://github.com/Comzvy/Paragrav/releases/download/v1.1.0/paragrav-v1.1.0-arm64.apk"),
        )
        assertTrue(
            "objects.githubusercontent.com allowed",
            AppUpdateManager.isAllowedGitHubUrl("https://objects.githubusercontent.com/github-production-release-asset-123/asset"),
        )
        assertTrue(
            "release-assets.githubusercontent.com allowed",
            AppUpdateManager.isAllowedGitHubUrl("https://release-assets.githubusercontent.com/github-production-release-asset/foo.apk"),
        )

        assertFalse("plain http rejected", AppUpdateManager.isAllowedGitHubUrl("http://github.com/Comzvy/Paragrav"))
        assertFalse("evil lookalike rejected", AppUpdateManager.isAllowedGitHubUrl("https://evil-github.com/a.apk"))
        assertFalse("evil suffix rejected", AppUpdateManager.isAllowedGitHubUrl("https://github.com.evil.org/a.apk"))
        assertFalse("embedded credentials rejected", AppUpdateManager.isAllowedGitHubUrl("https://user:pass@github.com/a.apk"))
        assertFalse("file scheme rejected", AppUpdateManager.isAllowedGitHubUrl("file:///etc/passwd"))
        assertFalse("blank rejected", AppUpdateManager.isAllowedGitHubUrl("   "))

        assertTrue("arm64 release apk matches", AppUpdateManager.matchesAndroidApkName("paragrav-v1.1.0-arm64.apk"))
        assertTrue("arm64 rc apk matches", AppUpdateManager.matchesAndroidApkName("paragrav-v2.0.0-rc.1-arm64.apk"))
        assertFalse("desktop zip rejected", AppUpdateManager.matchesAndroidApkName("paragrav-desktop-v1.1.0-windows-amd64.zip"))
        assertFalse("dev apk rejected", AppUpdateManager.matchesAndroidApkName("paragrav-dev.apk"))
        assertFalse("x86_64 apk rejected", AppUpdateManager.matchesAndroidApkName("paragrav-v1.1.0-x86_64.apk"))
        assertFalse("SHA256SUMS rejected", AppUpdateManager.matchesAndroidApkName("SHA256SUMS.txt"))
    }

    private fun testReleaseParsingAndSha256Sums() {
        val digestHex = "a".repeat(64)
        val releasesJson = """
        [
          {
            "tag_name": "v2.0.0-draft",
            "name": "Draft",
            "draft": true,
            "prerelease": false,
            "html_url": "https://github.com/Comzvy/Paragrav/releases/tag/v2.0.0-draft",
            "assets": [
              {"name": "paragrav-v2.0.0-draft-arm64.apk", "browser_download_url": "https://github.com/Comzvy/Paragrav/releases/download/v2.0.0-draft/paragrav-v2.0.0-draft-arm64.apk", "size": 100, "state": "uploaded"}
            ]
          },
          {
            "tag_name": "v1.3.0-rc.1",
            "name": "Paragrav v1.3.0 RC1",
            "draft": false,
            "prerelease": true,
            "body": "## RC Notes\n- Faster updates",
            "html_url": "https://github.com/Comzvy/Paragrav/releases/tag/v1.3.0-rc.1",
            "assets": [
              {"name": "paragrav-v1.3.0-rc.1-arm64.apk", "browser_download_url": "https://github.com/Comzvy/Paragrav/releases/download/v1.3.0-rc.1/paragrav-v1.3.0-rc.1-arm64.apk", "size": 2048, "digest": "sha256:$digestHex", "state": "uploaded"}
            ]
          },
          {
            "tag_name": "v1.2.0",
            "name": "Paragrav v1.2.0",
            "draft": false,
            "prerelease": false,
            "body": "## Highlights\n- In-app updater",
            "html_url": "https://github.com/Comzvy/Paragrav/releases/tag/v1.2.0",
            "assets": [
              {"name": "paragrav-desktop-v1.2.0-windows-amd64.zip", "browser_download_url": "https://github.com/Comzvy/Paragrav/releases/download/v1.2.0/paragrav-desktop-v1.2.0-windows-amd64.zip", "size": 5000, "state": "uploaded"},
              {"name": "paragrav-v1.2.0-arm64.apk", "browser_download_url": "https://github.com/Comzvy/Paragrav/releases/download/v1.2.0/paragrav-v1.2.0-arm64.apk", "size": 4096, "state": "uploaded"},
              {"name": "SHA256SUMS.txt", "browser_download_url": "https://github.com/Comzvy/Paragrav/releases/download/v1.2.0/SHA256SUMS.txt", "size": 256, "state": "uploaded"}
            ]
          }
        ]
        """.trimIndent()

        val stable = AppUpdateManager.selectReleaseCandidate(releasesJson, includePrereleases = false)
        assertTrue("stable candidate found", stable != null)
        assertEq("stable skips draft and prerelease", "1.2.0", stable!!.version)
        assertEq("selects arm64 apk over desktop zip", "paragrav-v1.2.0-arm64.apk", stable.assetName)
        assertTrue("captures SHA256SUMS.txt url", stable.checksumsUrl.endsWith("/SHA256SUMS.txt"))
        assertEq("captures release markdown notes", "## Highlights\n- In-app updater", stable.notes)

        val withPre = AppUpdateManager.selectReleaseCandidate(releasesJson, includePrereleases = true)
        assertTrue("prerelease candidate found", withPre != null)
        assertEq("prerelease selected when enabled", "1.3.0-rc.1", withPre!!.version)
        assertEq("parses GitHub asset sha256 digest", digestHex, withPre.assetSha256)

        val hash1 = "1".repeat(64)
        val hash2 = "2".repeat(64)
        val sums = """
            # Paragrav checksums
            $hash1  paragrav-desktop-v1.2.0-windows-amd64.zip
            $hash2 *dist/paragrav-v1.2.0-arm64.apk
        """.trimIndent()
        assertEq("parseSha256Sums finds exact asset basename", hash2, AppUpdateManager.parseSha256Sums(sums, "paragrav-v1.2.0-arm64.apk"))
        assertEq("parseSha256Sums returns null for missing asset", null, AppUpdateManager.parseSha256Sums(sums, "other.apk"))

        assertEq("Content-Range start parsed", 512L, AppUpdateManager.parseContentRangeStart("bytes 512-1023/1024"))
        assertEq("Content-Range total parsed", 1024L, AppUpdateManager.parseContentRangeTotal("bytes */1024"))
        assertEq("malformed Content-Range returns null", null, AppUpdateManager.parseContentRangeStart("invalid"))
    }

    private fun testVerifyDownloadedApkFailClosed() {
        val tmpDir = Files.createTempDirectory("paragrav-upd-verify-").toFile()
        try {
            val f = File(tmpDir, "paragrav-v1.2.0-arm64.apk")
            val content = "FAKE-APK-PAYLOAD-FOR-VERIFICATION-TEST".toByteArray(StandardCharsets.UTF_8)
            f.writeBytes(content)
            val goodSha = Sha256.of(f)

            assertEq(
                "valid apk passes",
                null,
                AppUpdateManager.verifyDownloadedApk(f, content.size.toLong(), goodSha, "com.paragrav", "com.paragrav"),
            )
            assertTrue(
                "size mismatch fails",
                AppUpdateManager.verifyDownloadedApk(f, content.size.toLong() + 10, goodSha, "com.paragrav", "com.paragrav") != null,
            )
            assertTrue(
                "sha256 mismatch fails",
                AppUpdateManager.verifyDownloadedApk(f, content.size.toLong(), "0".repeat(64), "com.paragrav", "com.paragrav") != null,
            )
            assertTrue(
                "null archive package fails closed",
                AppUpdateManager.verifyDownloadedApk(f, content.size.toLong(), goodSha, null, "com.paragrav") != null,
            )
            assertTrue(
                "package mismatch (dev vs release) fails closed",
                AppUpdateManager.verifyDownloadedApk(f, content.size.toLong(), goodSha, "com.paragrav", "com.paragrav.dev") != null,
            )
            assertTrue(
                "missing sha256 fails closed",
                AppUpdateManager.verifyDownloadedApk(f, content.size.toLong(), "", "com.paragrav", "com.paragrav") != null,
            )
        } finally {
            tmpDir.deleteRecursively()
        }
    }

    private class MockHttpResponse(
        val status: Int,
        val reason: String,
        val headers: Map<String, String> = emptyMap(),
        val body: ByteArray? = null,
    )

    private class LoopbackHttpTestServer(
        private val handler: (path: String, headers: Map<String, String>) -> MockHttpResponse,
    ) {
        private val serverSocket = ServerSocket(0, 16, InetAddress.getByName("127.0.0.1"))
        private val running = AtomicBoolean(false)
        private var acceptThread: Thread? = null

        val port: Int get() = serverSocket.localPort

        fun start() {
            running.set(true)
            acceptThread = Thread {
                while (running.get()) {
                    val client = try {
                        serverSocket.accept()
                    } catch (_: Exception) {
                        break
                    }
                    try {
                        client.use { sock ->
                            sock.soTimeout = 5000
                            val reader = BufferedReader(InputStreamReader(sock.getInputStream(), StandardCharsets.ISO_8859_1))
                            val requestLine = reader.readLine() ?: return@use
                            val parts = requestLine.split(" ")
                            val rawPath = if (parts.size >= 2) parts[1] else "/"
                            val path = rawPath.substringBefore("?")
                            val reqHeaders = LinkedHashMap<String, String>()
                            while (true) {
                                val line = reader.readLine() ?: break
                                if (line.isEmpty()) break
                                val colon = line.indexOf(':')
                                if (colon > 0) {
                                    val k = line.substring(0, colon).trim().lowercase(Locale.ROOT)
                                    val v = line.substring(colon + 1).trim()
                                    reqHeaders[k] = v
                                }
                            }
                            val resp = handler(path, reqHeaders)
                            val out = sock.getOutputStream()
                            val sb = StringBuilder()
                            sb.append("HTTP/1.1 ").append(resp.status).append(' ').append(resp.reason).append("\r\n")
                            for ((k, v) in resp.headers) {
                                sb.append(k).append(": ").append(v).append("\r\n")
                            }
                            if (resp.body != null && resp.headers.keys.none { it.equals("Content-Length", ignoreCase = true) }) {
                                sb.append("Content-Length: ").append(resp.body.size).append("\r\n")
                            }
                            sb.append("Connection: close\r\n\r\n")
                            out.write(sb.toString().toByteArray(StandardCharsets.ISO_8859_1))
                            if (resp.body != null && resp.body.isNotEmpty()) {
                                out.write(resp.body)
                            }
                            out.flush()
                        }
                    } catch (_: Exception) {
                        // Ignore client disconnect during test teardown.
                    }
                }
            }.apply {
                isDaemon = true
                start()
            }
        }

        fun stop() {
            running.set(false)
            try {
                serverSocket.close()
            } catch (_: Exception) {}
            try {
                acceptThread?.join(2000)
            } catch (_: Exception) {}
        }
    }

    private fun testLoopbackCheckResumeDownloadAndTamperRejection() {
        val tmpDir = Files.createTempDirectory("paragrav-upd-e2e-").toFile()
        val payload = ByteArray(128 * 1024) { i -> ((i * 31 + 7) and 0xFF).toByte() }
        val tmpHashFile = File(tmpDir, "hash-src.bin").apply { writeBytes(payload) }
        val payloadSha = Sha256.of(tmpHashFile)
        tmpHashFile.delete()

        val latestHits = AtomicInteger(0)
        val apkHits = AtomicInteger(0)
        val sawRangeHeader = AtomicInteger(0)
        val serveCorruptApk = AtomicBoolean(false)
        var baseUrl = ""

        val server = LoopbackHttpTestServer { path, reqHeaders ->
            when (path) {
                "/repos/Comzvy/Paragrav/releases/latest" -> {
                    latestHits.incrementAndGet()
                    if (reqHeaders["if-none-match"] == "\"etag-v120\"") {
                        MockHttpResponse(304, "Not Modified")
                    } else {
                        val body = """
                        {
                          "tag_name": "v1.2.0",
                          "name": "Paragrav v1.2.0",
                          "draft": false,
                          "prerelease": false,
                          "body": "## What's New\n- Direct in-app updater\n- Resumable APK downloads",
                          "html_url": "https://github.com/Comzvy/Paragrav/releases/tag/v1.2.0",
                          "published_at": "2026-12-20T00:00:00Z",
                          "assets": [
                            {
                              "name": "paragrav-v1.2.0-arm64.apk",
                              "browser_download_url": "$baseUrl/download/paragrav-v1.2.0-arm64.apk",
                              "size": ${payload.size},
                              "state": "uploaded"
                            },
                            {
                              "name": "SHA256SUMS.txt",
                              "browser_download_url": "$baseUrl/download/SHA256SUMS.txt",
                              "size": 120,
                              "state": "uploaded"
                            }
                          ]
                        }
                        """.trimIndent().toByteArray(StandardCharsets.UTF_8)
                        MockHttpResponse(
                            status = 200,
                            reason = "OK",
                            headers = mapOf(
                                "Content-Type" to "application/json",
                                "ETag" to "\"etag-v120\"",
                            ),
                            body = body,
                        )
                    }
                }
                "/download/SHA256SUMS.txt" -> {
                    val body = "$payloadSha  paragrav-v1.2.0-arm64.apk\n".toByteArray(StandardCharsets.UTF_8)
                    MockHttpResponse(
                        status = 200,
                        reason = "OK",
                        headers = mapOf("Content-Type" to "text/plain"),
                        body = body,
                    )
                }
                "/download/paragrav-v1.2.0-arm64.apk" -> {
                    val hit = apkHits.incrementAndGet()
                    // First hit simulates a transient 503 error to verify exponential retry.
                    if (hit == 1 && !serveCorruptApk.get()) {
                        MockHttpResponse(503, "Service Unavailable", body = ByteArray(0))
                    } else {
                        val data = if (serveCorruptApk.get()) {
                            payload.copyOf().also { it[0] = (it[0].toInt() xor 0xFF).toByte() }
                        } else {
                            payload
                        }
                        val range = reqHeaders["range"]
                        if (range != null && range.startsWith("bytes=")) {
                            sawRangeHeader.incrementAndGet()
                            val start = range.removePrefix("bytes=").substringBefore("-").toInt()
                            val slice = data.copyOfRange(start, data.size)
                            MockHttpResponse(
                                status = 206,
                                reason = "Partial Content",
                                headers = mapOf(
                                    "Content-Range" to "bytes $start-${data.size - 1}/${data.size}",
                                    "Content-Length" to slice.size.toString(),
                                ),
                                body = slice,
                            )
                        } else {
                            MockHttpResponse(
                                status = 200,
                                reason = "OK",
                                headers = mapOf("Content-Length" to data.size.toString()),
                                body = data,
                            )
                        }
                    }
                }
                else -> MockHttpResponse(404, "Not Found", body = ByteArray(0))
            }
        }
        baseUrl = "http://127.0.0.1:${server.port}"

        server.start()
        try {
            val prefs = MemoryPrefs()
            val cacheDir = File(tmpDir, "cache").apply { mkdirs() }
            val emittedStates = ArrayList<String>()

            val engine = AppUpdateManager.UpdaterEngine(
                apiBase = baseUrl,
                currentVersionProvider = { "1.0.0" },
                currentVersionCodeProvider = { 1 },
                urlValidator = { u -> u != null && u.startsWith(baseUrl) },
                archivePackageResolver = { "com.paragrav" },
                sleepFn = { /* instant retries in unit test */ },
                nowMsProvider = { 1_700_000_000_000L },
            )
            engine.addListener { json -> emittedStates.add(json) }

            // 1. Check finds v1.2.0 + resolves SHA-256 from SHA256SUMS.txt
            val firstSnap = engine.runCheckBlocking(prefs, "com.paragrav", true)
            assertTrue("first check finds update", firstSnap.updateAvailable)
            assertEq("first check state is available", "available", firstSnap.state)
            assertEq("resolved version 1.2.0", "1.2.0", firstSnap.latestRelease?.version)
            assertEq("resolved sha256 from SHA256SUMS.txt", payloadSha, firstSnap.latestRelease?.assetSha256)
            assertTrue("state listener emitted events", emittedStates.isNotEmpty())

            // 2. Second check uses ETag -> 304 Not Modified -> still returns v1.2.0
            val secondSnap = engine.runCheckBlocking(prefs, "com.paragrav", true)
            assertTrue("second check (304 ETag) keeps updateAvailable", secondSnap.updateAvailable)
            assertEq("second check hit server with ETag", 2, latestHits.get())

            // 3. Pre-seed half of `.part` to verify HTTP 206 resume + transient 503 retry
            val updatesDir = File(cacheDir, AppUpdateManager.UPDATES_CACHE_SUBDIR).apply { mkdirs() }
            val partial = File(updatesDir, "paragrav-v1.2.0-arm64.apk.part")
            val half = payload.size / 2
            partial.writeBytes(payload.copyOfRange(0, half))
            val staleOldApk = File(updatesDir, "paragrav-v1.0.5-arm64.apk").apply { writeText("stale") }

            val dlSnap = engine.runDownloadBlocking(firstSnap.latestRelease!!, cacheDir, "com.paragrav", true)
            assertEq("download reached ready state", "ready", dlSnap.state)
            assertTrue("checksumVerified is true", dlSnap.checksumVerified)
            assertTrue("server received HTTP Range header", sawRangeHeader.get() >= 1)
            assertTrue("retry occurred after 503", apkHits.get() >= 2)
            assertFalse("stale older APK deleted", staleOldApk.exists())
            assertFalse("partial file promoted away", partial.exists())
            val finalApk = File(dlSnap.downloadedPath)
            assertTrue("final verified APK exists", finalApk.isFile)
            assertEq("final APK sha256 matches exact payload", payloadSha, Sha256.of(finalApk))

            // 4. Verify state JSON structure matches WebView contract
            val parsedJson = JSONObject(dlSnap.toJsonString())
            assertEq("json platform is android", "android", parsedJson.getString("platform"))
            assertEq("json state is ready", "ready", parsedJson.getString("state"))
            assertTrue("json latestRelease present", parsedJson.optJSONObject("latestRelease") != null)

            // 5. clearStaleCache must NOT delete an active Ready APK
            engine.clearStaleCache(cacheDir)
            assertTrue("clearStaleCache preserves Ready APK", finalApk.isFile)

            // 6. Resolve ready APK for install verifies containment + package match
            val (resolvedFile, resolveErr) = engine.resolveReadyApkForInstall(cacheDir, "com.paragrav")
            assertEq("resolveReadyApkForInstall error is null", null, resolveErr)
            assertEq("resolveReadyApkForInstall returns canonical APK", finalApk.canonicalPath, resolvedFile?.canonicalPath)

            // 7. Tampered download fails SHA-256 verification and deletes corrupt file
            serveCorruptApk.set(true)
            finalApk.delete()
            val corruptSnap = engine.runDownloadBlocking(firstSnap.latestRelease, cacheDir, "com.paragrav", true)
            assertEq("corrupt download transitions to error", "error", corruptSnap.state)
            assertTrue("corrupt download reports SHA-256 failure", corruptSnap.lastError.contains("SHA-256"))
            assertFalse("corrupt partial deleted", partial.exists())
            assertFalse("corrupt final APK never created", finalApk.exists())
        } finally {
            server.stop()
            tmpDir.deleteRecursively()
        }
    }

    @Test
    fun runSuite() {
        passed = 0
        testSemVerAndVersionNormalization()
        testGitHubUrlAllowlistAndApkRegex()
        testReleaseParsingAndSha256Sums()
        testVerifyDownloadedApkFailClosed()
        testLoopbackCheckResumeDownloadAndTamperRejection()
        println("AppUpdateManagerTest: ALL $passed ASSERTIONS PASSED")
    }

    companion object {
        @JvmStatic
        fun main(args: Array<String>) {
            AppUpdateManagerTest().runSuite()
        }
    }
}

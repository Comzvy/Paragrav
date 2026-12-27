package com.paragrav.remote

import android.webkit.JavascriptInterface
import com.paragrav.ai.AiModelManager
import com.paragrav.ai.CloudCodeHybridProxy
import org.json.JSONArray
import org.json.JSONObject
import org.junit.Test
import java.io.ByteArrayOutputStream
import java.io.IOException
import java.net.InetAddress
import java.net.ServerSocket
import java.net.Socket
import java.net.SocketTimeoutException
import java.nio.charset.StandardCharsets
import java.util.concurrent.atomic.AtomicInteger
import java.util.concurrent.atomic.AtomicReference

/**
 * Pure-JVM unit & integration test suite for Issue #2 (Remote Desktop Android BYOK):
 * - [RemoteByokLanServer]: isolated socket, constant-time path token, Origin/Sec-Fetch-Site/CORS
 *   rejection, stripped path delegation, chunked request body, LAN IP prioritization & cellular
 *   exclusion, host override validation, slowloris deadline, and bounded concurrency pool.
 * - [RemoteDesktopManager]: Remote BYOK prefs parsing, normalization, and injection rejection.
 * - [RemoteWorkspaceBridge]: token-gating across all 4 BYOK methods and secret redaction.
 * - [RemoteByokCoordinator]: POSIX & Windows `file://` URI builder, canonical reset URL constant
 *   (`https://daily-cloudcode-pa.googleapis.com`, NEVER `""`), terminal command PTY-echo immunity,
 *   ConnectRPC 5-byte streaming framing, ConPTY ANSI parsing, Boq relay rejection detection,
 *   BYOK model counting, and diagnostic secret redaction.
 * - [CloudCodeHybridProxy]: `strictOAuthPassthrough` public authorization contract.
 */
class RemoteByokTest {

    @Test
    @Throws(Exception::class)
    fun runSuite() {
        runInternal()
    }

    companion object {
        private var passed = 0

        @JvmStatic
        @Throws(Exception::class)
        fun main(args: Array<String>) {
            runInternal()
        }

        @Throws(Exception::class)
        private fun runInternal() {
            passed = 0
            testResetUrlConstantAndStrictOAuthPublicContract()
            testLanServerHostValidationAndIpPrioritization()
            testLanServerLiveSecurityAndDelegation()
            testLanServerHardeningAndLimits()
            testRemoteDesktopManagerByokPrefs()
            testRemoteWorkspaceBridgeTokenGatingAndSecretRedaction()
            testUriBuilderTerminalHelpersAndBoqDetection()
            testCoordinatorLifecycleAndFailureCleanup()
            testRemoteDesktopAiConfigClientAndBridge()
            testRemoteDesktopLocalAiAndAmbientSync()
            println("PASS: RemoteByokTest ($passed assertions)")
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

        private fun assertFalse(label: String, cond: Boolean) {
            if (cond) {
                throw AssertionError("$label: expected false")
            }
            passed++
        }

        private fun assertNull(label: String, actual: Any?) {
            if (actual != null) {
                throw AssertionError("$label: expected null but got <$actual>")
            }
            passed++
        }

        @Throws(IOException::class)
        private fun sendRawHttp(port: Int, rawRequest: String): String {
            Socket("127.0.0.1", port).use { sock ->
                sock.soTimeout = 3000
                val out = sock.getOutputStream()
                out.write(rawRequest.toByteArray(StandardCharsets.UTF_8))
                out.flush()
                val input = sock.getInputStream()
                val baos = ByteArrayOutputStream()
                val buf = ByteArray(4096)
                var n: Int
                while (input.read(buf).also { n = it } != -1) {
                    baos.write(buf, 0, n)
                }
                return String(baos.toByteArray(), StandardCharsets.UTF_8)
            }
        }

        private fun testResetUrlConstantAndStrictOAuthPublicContract() {
            assertEq(
                "DEFAULT_CLOUDCODE_RESET_URL must match canonical Google endpoint",
                "https://daily-cloudcode-pa.googleapis.com",
                RemoteByokCoordinator.DEFAULT_CLOUDCODE_RESET_URL,
            )
            assertFalse(
                "DEFAULT_CLOUDCODE_RESET_URL must NEVER be empty",
                RemoteByokCoordinator.DEFAULT_CLOUDCODE_RESET_URL.trim().isEmpty(),
            )
            assertEq(
                "CloudCodeHybridProxy.DEFAULT_CLOUDCODE_URL matches",
                RemoteByokCoordinator.DEFAULT_CLOUDCODE_RESET_URL,
                CloudCodeHybridProxy.DEFAULT_CLOUDCODE_URL,
            )

            // Strict OAuth passthrough preserves Desktop Bearer header even when Android override token exists
            assertEq(
                "strict OAuth passthrough ignores Android override token",
                "Bearer desktop-ya29-token",
                CloudCodeHybridProxy.resolveEffectiveAuthorizationHeader(
                    "Bearer desktop-ya29-token",
                    "android-override-ya29",
                    true,
                ),
            )
            assertEq(
                "local mode applies Android override token when non-empty",
                "Bearer android-override-ya29",
                CloudCodeHybridProxy.resolveEffectiveAuthorizationHeader(
                    "Bearer desktop-ya29-token",
                    "android-override-ya29",
                    false,
                ),
            )
        }

        private fun testLanServerHostValidationAndIpPrioritization() {
            // Host validation
            assertEq("empty host override", "", RemoteByokLanServer.sanitizeLanHostOverride(""))
            assertEq("whitespace host override", "", RemoteByokLanServer.sanitizeLanHostOverride("   "))
            assertEq("valid IPv4", "192.168.1.42", RemoteByokLanServer.sanitizeLanHostOverride("  192.168.1.42  "))
            assertEq("valid Tailscale CGNAT", "100.88.12.3", RemoteByokLanServer.sanitizeLanHostOverride("100.88.12.3"))
            assertEq("valid adb reverse loopback", "127.0.0.1", RemoteByokLanServer.sanitizeLanHostOverride("127.0.0.1"))
            assertEq(
                "valid hostname",
                "pixel-9.tailnet.ts.net",
                RemoteByokLanServer.sanitizeLanHostOverride("pixel-9.tailnet.ts.net"),
            )
            assertEq(
                "valid IPv6 bare",
                "fd7a:115c:a1e0::1",
                RemoteByokLanServer.sanitizeLanHostOverride("fd7a:115c:a1e0::1"),
            )
            assertEq(
                "valid IPv6 bracketed unwrapped",
                "fd7a:115c:a1e0::1",
                RemoteByokLanServer.sanitizeLanHostOverride("[fd7a:115c:a1e0::1]"),
            )

            // Injection / invalid hosts rejected
            assertNull("reject URL scheme", RemoteByokLanServer.sanitizeLanHostOverride("http://192.168.1.5"))
            assertNull("reject path injection", RemoteByokLanServer.sanitizeLanHostOverride("192.168.1.5/evil"))
            assertNull("reject userinfo injection", RemoteByokLanServer.sanitizeLanHostOverride("user@192.168.1.5"))
            assertNull("reject port suffix", RemoteByokLanServer.sanitizeLanHostOverride("192.168.1.5:8080"))
            assertNull("reject query injection", RemoteByokLanServer.sanitizeLanHostOverride("192.168.1.5?a=1"))
            assertNull("reject CRLF injection", RemoteByokLanServer.sanitizeLanHostOverride("192.168.1.5\r\nX: y"))
            assertNull("reject space", RemoteByokLanServer.sanitizeLanHostOverride("192.168.1.5 evil"))
            assertNull("reject out-of-range octet", RemoteByokLanServer.sanitizeLanHostOverride("192.168.1.256"))
            assertNull("reject leading dash hostname", RemoteByokLanServer.sanitizeLanHostOverride("-bad.local"))

            // URL formatting + token redaction
            assertEq(
                "IPv4 actual URL",
                "http://192.168.1.5:45271/cloudcode/abc123",
                RemoteByokLanServer.buildActualCloudCodeUrl("192.168.1.5", 45271, "abc123"),
            )
            assertEq(
                "IPv4 redacted URL never contains token",
                "http://192.168.1.5:45271/cloudcode/<token>",
                RemoteByokLanServer.buildRedactedCloudCodeUrl("192.168.1.5", 45271),
            )
            assertEq(
                "IPv6 redacted URL brackets host",
                "http://[fd7a:115c:a1e0::1]:45271/cloudcode/<token>",
                RemoteByokLanServer.buildRedactedCloudCodeUrl("fd7a:115c:a1e0::1", 45271),
            )

            // LAN IP prioritization & cellular carrier exclusion
            val cands = listOf(
                RemoteByokLanServer.InterfaceCandidate("rmnet_data0", "100.70.1.5"),
                RemoteByokLanServer.InterfaceCandidate("ccmni0", "10.20.30.40"),
                RemoteByokLanServer.InterfaceCandidate("lo", "127.0.0.1"),
                RemoteByokLanServer.InterfaceCandidate("wlan0", "169.254.1.2"),
                RemoteByokLanServer.InterfaceCandidate("eth0", "172.16.0.9"),
                RemoteByokLanServer.InterfaceCandidate("wlan0", "192.168.1.25"),
                RemoteByokLanServer.InterfaceCandidate("tun0", "100.88.42.7"),
                RemoteByokLanServer.InterfaceCandidate("ap0", "192.168.43.1"),
            )
            val ranked = RemoteByokLanServer.prioritizeLanCandidates(cands)
            assertEq("ranked count excludes cellular/loopback/link-local", 4, ranked.size)
            assertEq("rank 0 is Tailscale/CGNAT tun0", "100.88.42.7", ranked[0])
            assertEq("rank 1 is Wi-Fi/Hotspot RFC1918", "192.168.1.25", ranked[1])
            assertEq("rank 2 is Hotspot ap0 RFC1918", "192.168.43.1", ranked[2])
            assertEq("rank 3 is Ethernet RFC1918", "172.16.0.9", ranked[3])
        }

        @Throws(Exception::class)
        private fun testLanServerLiveSecurityAndDelegation() {
            val lastPath = AtomicReference("")
            val lastBody = AtomicReference("")
            val lastAuth = AtomicReference("")
            val delegateCalls = AtomicInteger(0)

            val server = RemoteByokLanServer(
                InetAddress.getByName("127.0.0.1"),
                RemoteByokLanServer.RequestDelegate { _, strippedPath, headers, bodyBytes, _, clientOut ->
                    delegateCalls.incrementAndGet()
                    lastPath.set(strippedPath)
                    lastBody.set(String(bodyBytes, StandardCharsets.UTF_8))
                    lastAuth.set(headers["Authorization"] ?: "")
                    val ok = "{\"ok\":true}".toByteArray(StandardCharsets.UTF_8)
                    val wire = "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: " +
                        "${ok.size}\r\nConnection: close\r\n\r\n"
                    clientOut.write(wire.toByteArray(StandardCharsets.US_ASCII))
                    clientOut.write(ok)
                    clientOut.flush()
                },
            )

            try {
                val port = server.start()
                assertTrue("ephemeral port > 0", port > 0)
                val token = server.getActiveToken()
                assertEq("token length is 64 hex chars", 64, token.length)

                // 1. Unknown path -> 404
                val r404 = sendRawHttp(port, "GET /gateway/exec HTTP/1.1\r\nHost: 127.0.0.1:$port\r\n\r\n")
                assertTrue("non-/cloudcode returns 404", r404.startsWith("HTTP/1.1 404 "))
                assertEq("delegate not invoked on 404", 0, delegateCalls.get())

                // 2. Wrong token -> 403 (and never leaks real token)
                val wrongToken = token.substring(0, 63) + if (token.endsWith("0")) "1" else "0"
                val rBadTok = sendRawHttp(
                    port,
                    "POST /cloudcode/$wrongToken/v1internal:fetchAvailableModels HTTP/1.1\r\n" +
                        "Host: 127.0.0.1:$port\r\nContent-Type: application/json\r\nContent-Length: 2\r\n\r\n{}",
                )
                assertTrue("wrong token returns 403", rBadTok.startsWith("HTTP/1.1 403 "))
                assertFalse("error body never leaks real token", rBadTok.contains(token))
                assertEq("delegate not invoked on bad token", 0, delegateCalls.get())

                // 3. Browser Origin header -> 403 even with VALID token
                val rOrigin = sendRawHttp(
                    port,
                    "POST /cloudcode/$token/v1internal:fetchAvailableModels HTTP/1.1\r\n" +
                        "Host: 127.0.0.1:$port\r\nOrigin: https://evil.example\r\n" +
                        "Content-Type: application/json\r\nContent-Length: 2\r\n\r\n{}",
                )
                assertTrue("Origin header returns 403", rOrigin.startsWith("HTTP/1.1 403 "))
                assertEq("delegate not invoked with Origin", 0, delegateCalls.get())

                // 4. Browser Sec-Fetch-Site header -> 403 even with VALID token
                val rSfs = sendRawHttp(
                    port,
                    "POST /cloudcode/$token/v1internal:fetchAvailableModels HTTP/1.1\r\n" +
                        "Host: 127.0.0.1:$port\r\nSec-Fetch-Site: same-site\r\n" +
                        "Content-Type: application/json\r\nContent-Length: 2\r\n\r\n{}",
                )
                assertTrue("Sec-Fetch-Site header returns 403", rSfs.startsWith("HTTP/1.1 403 "))
                assertEq("delegate not invoked with Sec-Fetch-Site", 0, delegateCalls.get())

                // 5. CORS-safelisted text/plain on POST -> 415
                val rCt = sendRawHttp(
                    port,
                    "POST /cloudcode/$token/v1internal:generateContent HTTP/1.1\r\n" +
                        "Host: 127.0.0.1:$port\r\nContent-Type: text/plain\r\nContent-Length: 2\r\n\r\n{}",
                )
                assertTrue("text/plain POST returns 415", rCt.startsWith("HTTP/1.1 415 "))
                assertEq("delegate not invoked on 415", 0, delegateCalls.get())

                // 5b. Duplicate/empty Origin & Sec-Fetch-Site bypass attempts -> 403
                val rDupOrigin = sendRawHttp(
                    port,
                    "POST /cloudcode/$token/v1internal:fetchAvailableModels HTTP/1.1\r\n" +
                        "Host: 127.0.0.1:$port\r\nOrigin: https://evil.com\r\nOrigin: \r\n" +
                        "Content-Type: application/json\r\nContent-Length: 2\r\n\r\n{}",
                )
                assertTrue("duplicate Origin ending empty returns 403", rDupOrigin.startsWith("HTTP/1.1 403 "))
                val rEmptyOrigin = sendRawHttp(
                    port,
                    "POST /cloudcode/$token/v1internal:fetchAvailableModels HTTP/1.1\r\n" +
                        "Host: 127.0.0.1:$port\r\nOrigin:\r\n" +
                        "Content-Type: application/json\r\nContent-Length: 2\r\n\r\n{}",
                )
                assertTrue("single empty Origin returns 403", rEmptyOrigin.startsWith("HTTP/1.1 403 "))
                val rEmptySfs = sendRawHttp(
                    port,
                    "POST /cloudcode/$token/v1internal:fetchAvailableModels HTTP/1.1\r\n" +
                        "Host: 127.0.0.1:$port\r\nSec-Fetch-Site: \r\n" +
                        "Content-Type: application/json\r\nContent-Length: 2\r\n\r\n{}",
                )
                assertTrue("single empty Sec-Fetch-Site returns 403", rEmptySfs.startsWith("HTTP/1.1 403 "))
                val rDupCt = sendRawHttp(
                    port,
                    "POST /cloudcode/$token/v1internal:generateContent HTTP/1.1\r\n" +
                        "Host: 127.0.0.1:$port\r\nContent-Type: text/plain\r\n" +
                        "Content-Type: application/json\r\nContent-Length: 2\r\n\r\n{}",
                )
                assertTrue("duplicate Content-Type with text/plain returns 415", rDupCt.startsWith("HTTP/1.1 415 "))
                val rConflictCl = sendRawHttp(
                    port,
                    "POST /cloudcode/$token/v1internal:generateContent HTTP/1.1\r\n" +
                        "Host: 127.0.0.1:$port\r\nContent-Type: application/json\r\n" +
                        "Content-Length: 2\r\nContent-Length: 5\r\n\r\n{}",
                )
                assertTrue("conflicting Content-Length returns 400", rConflictCl.startsWith("HTTP/1.1 400 "))
                assertEq("delegate still not invoked after smuggling attempts", 0, delegateCalls.get())

                // 6. Valid token + JSON body -> stripped path + query preserved + Desktop Bearer intact
                val rOk = sendRawHttp(
                    port,
                    "POST /cloudcode/$token/v1internal:streamGenerateContent?alt=sse HTTP/1.1\r\n" +
                        "Host: 127.0.0.1:$port\r\nAuthorization: Bearer desktop-oauth-xyz\r\n" +
                        "Content-Type: application/json\r\nContent-Length: 17\r\n\r\n{\"model\":\"m-123\"}",
                )
                assertTrue("valid token returns 200", rOk.startsWith("HTTP/1.1 200 "))
                assertEq("delegate called once", 1, delegateCalls.get())
                assertEq(
                    "token stripped and query preserved",
                    "/cloudcode/v1internal:streamGenerateContent?alt=sse",
                    lastPath.get(),
                )
                assertEq("request body preserved", "{\"model\":\"m-123\"}", lastBody.get())
                assertEq("Desktop Authorization header preserved", "Bearer desktop-oauth-xyz", lastAuth.get())

                // 7. Chunked request body support
                val rChunked = sendRawHttp(
                    port,
                    "POST /cloudcode/$token/v1internal:generateContent HTTP/1.1\r\n" +
                        "Host: 127.0.0.1:$port\r\nContent-Type: application/json\r\n" +
                        "Transfer-Encoding: chunked\r\n\r\n7\r\n{\"a\":1}\r\n0\r\n\r\n",
                )
                assertTrue("chunked body returns 200", rChunked.startsWith("HTTP/1.1 200 "))
                assertEq("chunked body decoded", "{\"a\":1}", lastBody.get())
            } finally {
                server.stop()
            }
            assertFalse("server stopped", server.isRunning())
            assertEq("token cleared on stop", "", server.getActiveToken())
        }

        private fun testRemoteDesktopManagerByokPrefs() {
            assertEq("default mode is loopback", "loopback", RemoteDesktopManager.normalizeByokMode(null))
            assertEq("unknown mode falls back to loopback", "loopback", RemoteDesktopManager.normalizeByokMode("bogus"))
            assertEq("lan mode normalized", "lan", RemoteDesktopManager.normalizeByokMode("  LAN "))

            val base = RemoteDesktopManager.ByokPrefs("loopback", false, "")
            val r1 = RemoteDesktopManager.parseAndMergeByokPrefs(
                base,
                "{\"mode\":\"lan\",\"autoSync\":true,\"lanHostOverride\":\" 100.88.1.9 \"}",
            )
            assertTrue("valid prefs update succeeds", r1.ok)
            assertEq("merged mode", "lan", r1.prefs.mode)
            assertTrue("merged autoSync", r1.prefs.autoSync)
            assertEq("merged trimmed lanHostOverride", "100.88.1.9", r1.prefs.lanHostOverride)

            // Partial update preserves unspecified fields
            val r2 = RemoteDesktopManager.parseAndMergeByokPrefs(r1.prefs, "{\"autoSync\":false}")
            assertTrue("partial update succeeds", r2.ok)
            assertEq("mode preserved", "lan", r2.prefs.mode)
            assertFalse("autoSync updated", r2.prefs.autoSync)
            assertEq("lanHostOverride preserved", "100.88.1.9", r2.prefs.lanHostOverride)

            // Invalid host override rejected cleanly without mutating base prefs
            val rBad = RemoteDesktopManager.parseAndMergeByokPrefs(
                r2.prefs,
                "{\"lanHostOverride\":\"192.168.1.1/evil?x=1\"}",
            )
            assertFalse("URL injection in lanHostOverride rejected", rBad.ok)
            assertEq("previous host preserved on failure", "100.88.1.9", rBad.prefs.lanHostOverride)
        }

        @Throws(Exception::class)
        private fun testRemoteWorkspaceBridgeTokenGatingAndSecretRedaction() {
            val enableCalls = AtomicInteger(0)
            val disableCalls = AtomicInteger(0)
            val fakeState = RemoteByokCoordinator.buildStateJson(
                true, true, true, false, "lan", true, "100.88.1.9",
                listOf("192.168.1.5"),
                RemoteByokLanServer.buildRedactedCloudCodeUrl("100.88.1.9", 45271),
                4, true, "active", "Direct LAN bridge active", false,
            )

            val bridge = RemoteWorkspaceBridge(
                object : RemoteWorkspaceBridge.ByokBridgeDelegate {
                    override fun getRemoteByokStateJson(): String = fakeState
                    override fun saveRemoteByokPrefsJson(prefsJson: String?): String = fakeState
                    override fun enableRemoteByokAsync(optionsJson: String?, requestId: String?) {
                        enableCalls.incrementAndGet()
                    }
                    override fun disableRemoteByokAsync(requestId: String?) {
                        disableCalls.incrementAndGet()
                    }
                },
                "secret-bridge-token-abcdef123456",
            )

            // Unauthorized requests rejected across all 4 BYOK methods
            assertTrue("getRemoteByokState rejects null token", bridge.getRemoteByokState(null).contains("\"ok\":false"))
            assertTrue("getRemoteByokState rejects wrong token", bridge.getRemoteByokState("wrong-token").contains("\"ok\":false"))
            assertTrue(
                "saveRemoteByokPrefs rejects wrong token",
                bridge.saveRemoteByokPrefs("wrong-token", "{}").contains("\"ok\":false"),
            )
            bridge.enableRemoteByokAsync("wrong-token", "{}", "req-1")
            bridge.disableRemoteByokAsync("wrong-token", "req-2")
            assertEq("enable not called when unauthorized", 0, enableCalls.get())
            assertEq("disable not called when unauthorized", 0, disableCalls.get())

            // Authorized calls succeed and verify exact 14-key JSON schema with redacted activeUrl
            val stateOut = bridge.getRemoteByokState("secret-bridge-token-abcdef123456")
            val obj = JSONObject(stateOut)
            assertTrue("state ok", obj.getBoolean("ok"))
            assertTrue("state enabled", obj.getBoolean("enabled"))
            assertTrue("state active", obj.getBoolean("active"))
            assertFalse("state busy", obj.getBoolean("busy"))
            assertEq("state mode", "lan", obj.getString("mode"))
            assertTrue("state autoSync", obj.getBoolean("autoSync"))
            assertEq("state lanHostOverride", "100.88.1.9", obj.getString("lanHostOverride"))
            assertEq("state detectedLanIps length", 1, obj.getJSONArray("detectedLanIps").length())
            assertEq("state activeUrl redacted", "http://100.88.1.9:45271/cloudcode/<token>", obj.getString("activeUrl"))
            assertEq("state modelCount", 4, obj.getInt("modelCount"))
            assertTrue("state hasAndroidProfiles", obj.getBoolean("hasAndroidProfiles"))
            assertEq("state status", "active", obj.getString("status"))
            assertFalse("state boqBlocked", obj.getBoolean("boqBlocked"))

            bridge.enableRemoteByokAsync("secret-bridge-token-abcdef123456", "{}", "req-3")
            bridge.disableRemoteByokAsync("secret-bridge-token-abcdef123456", "req-4")
            assertEq("enable called when authorized", 1, enableCalls.get())
            assertEq("disable called when authorized", 1, disableCalls.get())
        }

        @Throws(Exception::class)
        private fun testUriBuilderTerminalHelpersAndBoqDetection() {
            // Path detection & joining
            assertFalse("POSIX path", RemoteByokCoordinator.isWindowsPath("/Users/alice/.paragrav"))
            assertTrue("Windows backslash path", RemoteByokCoordinator.isWindowsPath("C:\\Users\\Alice\\.paragrav"))
            assertTrue("Windows forward-slash drive path", RemoteByokCoordinator.isWindowsPath("D:/Users/Alice/.paragrav"))
            assertTrue("Windows UNC path", RemoteByokCoordinator.isWindowsPath("\\\\server\\share\\agy"))

            val posixPath = RemoteByokCoordinator.joinTargetPath(
                "/Users/Alice Smith/.paragrav/", "agy-remote-byok", "proxy.mjs", false,
            )
            assertEq("POSIX joined path", "/Users/Alice Smith/.paragrav/agy-remote-byok/proxy.mjs", posixPath)
            assertEq(
                "POSIX file URI encodes spaces",
                "file:///Users/Alice%20Smith/.paragrav/agy-remote-byok/proxy.mjs",
                RemoteByokCoordinator.toFileUri(posixPath, false),
            )

            val winPath = RemoteByokCoordinator.joinTargetPath(
                "C:\\Users\\Alice Smith\\.paragrav\\", "agy-remote-byok", "config.json", true,
            )
            assertEq("Windows joined path", "C:\\Users\\Alice Smith\\.paragrav\\agy-remote-byok\\config.json", winPath)
            assertEq(
                "Windows file URI keeps C: colon and encodes spaces",
                "file:///C:/Users/Alice%20Smith/.paragrav/agy-remote-byok/config.json",
                RemoteByokCoordinator.toFileUri(winPath, true),
            )
            assertEq(
                "Windows joinTargetPath with empty subDir emits single backslash",
                "C:\\Users\\Alice\\.paragrav\\scratch\\paragrav-desktop-remote.json",
                RemoteByokCoordinator.joinTargetPath(
                    "C:\\Users\\Alice\\.paragrav\\scratch", "", "paragrav-desktop-remote.json", true,
                ),
            )
            assertEq(
                "POSIX joinTargetPath with empty subDir emits single slash",
                "/Users/alice/.paragrav/scratch/paragrav-desktop-remote.json",
                RemoteByokCoordinator.joinTargetPath(
                    "/Users/alice/.paragrav/scratch/", "", "paragrav-desktop-remote.json", false,
                ),
            )

            assertEq(
                "Windows UNC file URI",
                "file://filesrv/my%20share/agy-remote-byok/proxy.mjs",
                RemoteByokCoordinator.toFileUri("\\\\filesrv\\my share\\agy-remote-byok\\proxy.mjs", true),
            )

            // Terminal command PTY-echo immunity
            val nonce = "deadbeef12345678"
            val posixCmd = RemoteByokCoordinator.buildTerminalLaunchCommand(
                "/home/u/agy-remote-byok/config.json", "/home/u/agy-remote-byok/launcher.mjs", false, nonce,
            )
            assertNull(
                "echoed POSIX command line must NOT trigger NODE_MISSING",
                RemoteByokCoordinator.parseTerminalLaunchOutcome(posixCmd, nonce),
            )

            // Executed POSIX output with ConPTY/xterm ANSI escapes parses cleanly
            val ready = RemoteByokCoordinator.parseTerminalLaunchOutcome(
                "$posixCmd\u001b[32m__AGY_BYOK_READY__:$nonce:{\"modelCount\":7,\"reused\":true}\u001b[0m\r\n",
                nonce,
            )
            assertTrue("parsed READY outcome", ready != null && ready.ready)
            assertEq("parsed READY modelCount", 7, ready!!.reportedModelCount)

            val missing = RemoteByokCoordinator.parseTerminalLaunchOutcome(
                "${posixCmd}__AGY_BYOK_ERR__:$nonce:NODE_MISSING\n",
                nonce,
            )
            assertTrue("parsed NODE_MISSING", missing != null && !missing.ready && "NODE_MISSING" == missing.code)

            // Windows launcher icacls :(OI)(CI)(F) on dir + :(F) on config.json + USERDOMAIN\USERNAME + pid validation
            val launcherSrc = RemoteByokCoordinator.buildLauncherScript(45269, nonce)
            assertTrue("launcher grants :(OI)(CI)(F) on parent dir", launcherSrc.contains(":(OI)(CI)(F)"))
            assertTrue("launcher grants :(F) for NTFS atomic rename", launcherSrc.contains(":(F)"))
            assertFalse("launcher must NOT use :(R,W) without DELETE", launcherSrc.contains(":(R,W)"))
            assertTrue("launcher prefers USERDOMAIN + USERNAME", launcherSrc.contains("USERDOMAIN"))
            assertTrue("launcher supports --init-only pre-hardening", launcherSrc.contains("--init-only"))
            assertTrue("launcher stores sidecar token in proxy.token", launcherSrc.contains("proxy.token"))
            assertTrue("launcher passes sidecar token by environment", launcherSrc.contains("AGY_BYOK_TOKEN"))
            assertTrue("launcher health check sends sidecar token header", launcherSrc.contains("X-Agy-Byok-Token"))
            assertFalse("launcher never puts sidecar token on argv", launcherSrc.contains("--token") || launcherSrc.contains("--auth-token"))
            assertTrue(
                "launcher validates existing.pid against proxy.pid and !== process.pid",
                launcherSrc.contains("pidFromFile === existing.pid") && launcherSrc.contains("existing.pid !== process.pid"),
            )
            assertTrue(
                "Windows rejects $ expansion char",
                RemoteByokCoordinator.containsUnsafePathChars("C:\\Users\\\$(calc)\\.paragrav", true),
            )
            assertTrue(
                "Windows rejects backtick char",
                RemoteByokCoordinator.containsUnsafePathChars("C:\\Users\\a`b\\.paragrav", true),
            )
            assertTrue(
                "Windows rejects % expansion char",
                RemoteByokCoordinator.containsUnsafePathChars("C:\\Users\\%PATH%\\.paragrav", true),
            )
            assertTrue(
                "Windows rejects & metachar",
                RemoteByokCoordinator.containsUnsafePathChars("C:\\Users\\a&calc\\.paragrav", true),
            )
            assertTrue(
                "Windows rejects | metachar",
                RemoteByokCoordinator.containsUnsafePathChars("C:\\Users\\a|b\\.paragrav", true),
            )
            assertTrue(
                "Windows rejects < > ^ ; ( ) ' ! metachars",
                RemoteByokCoordinator.containsUnsafePathChars("C:\\Users\\a<b", true)
                    && RemoteByokCoordinator.containsUnsafePathChars("C:\\Users\\a>b", true)
                    && RemoteByokCoordinator.containsUnsafePathChars("C:\\Users\\a^b", true)
                    && RemoteByokCoordinator.containsUnsafePathChars("C:\\Users\\a;b", true)
                    && RemoteByokCoordinator.containsUnsafePathChars("C:\\Users\\a(b)", true)
                    && RemoteByokCoordinator.containsUnsafePathChars("C:\\Users\\a'b", true)
                    && RemoteByokCoordinator.containsUnsafePathChars("C:\\Users\\a!b", true),
            )
            assertTrue(
                "POSIX rejects ! and shell metachars",
                RemoteByokCoordinator.containsUnsafePathChars("/home/alice!/agy", false)
                    && RemoteByokCoordinator.containsUnsafePathChars("/home/a&b/agy", false)
                    && RemoteByokCoordinator.containsUnsafePathChars("/home/a'b/agy", false),
            )
            assertFalse(
                "Windows allows normal spaces",
                RemoteByokCoordinator.containsUnsafePathChars("C:\\Users\\Alice Smith\\.paragrav", true),
            )
            assertFalse(
                "POSIX allows normal spaces",
                RemoteByokCoordinator.containsUnsafePathChars("/Users/Alice Smith/.paragrav", false),
            )

            // Pre-flight init command locks directory before config.json is ever pushed
            val winInitCmd = RemoteByokCoordinator.buildTerminalInitCommand(
                "C:\\u\\agy-remote-byok", "C:\\u\\agy-remote-byok\\launcher.mjs", true, nonce,
            )
            assertTrue(
                "Windows init command locks parent dir with quoted %USERNAME%:(OI)(CI)(F)",
                winInitCmd.contains("icacls \"C:\\u\\agy-remote-byok\" /inheritance:r /grant:r \"%USERNAME%:(OI)(CI)(F)\""),
            )
            assertTrue(
                "Windows init command invokes launcher --init-only",
                winInitCmd.contains("--init-only --nonce $nonce"),
            )
            val posixInitCmd = RemoteByokCoordinator.buildTerminalInitCommand(
                "/home/u/agy-remote-byok", "/home/u/agy-remote-byok/launcher.mjs", false, nonce,
            )
            assertTrue(
                "POSIX init command chmods dir 700 and single-quotes args",
                posixInitCmd.contains("chmod 700") && posixInitCmd.contains("'/home/u/agy-remote-byok'"),
            )

            // Windows missing node fallback detection + ConPTY 80-col line-wrap immunity
            val winCmd = RemoteByokCoordinator.buildTerminalLaunchCommand(
                "C:\\u\\config.json", "C:\\u\\launcher.mjs", true, nonce,
            )
            assertTrue(
                "Windows command locks config.json via quoted %USERNAME%:F icacls before node",
                winCmd.contains("icacls \"C:\\u\\config.json\" /inheritance:r /grant:r \"%USERNAME%:F\""),
            )
            assertTrue(
                "POSIX launch command single-quotes paths (immune to ! histexpand)",
                posixCmd.contains("'/home/u/agy-remote-byok/config.json' '/home/u/agy-remote-byok/launcher.mjs'"),
            )
            assertTrue(
                "Windows command escapes sentinel with ^ against ConPTY echo wrap",
                winCmd.contains("__AGY_BYOK_^END_$nonce"),
            )
            assertNull(
                "echoed Windows command line must NOT trigger outcome",
                RemoteByokCoordinator.parseTerminalLaunchOutcome(winCmd, nonce),
            )
            assertNull(
                "ConPTY-wrapped echoed sentinel line must NOT trigger outcome",
                RemoteByokCoordinator.parseTerminalLaunchOutcome("cmd /c echo\r\n__AGY_BYOK_^END_$nonce\r\n", nonce),
            )
            val winMissing = RemoteByokCoordinator.parseTerminalLaunchOutcome(
                "$winCmd'node' is not recognized as an internal or external command.\r\n__AGY_BYOK_END_$nonce\r\n",
                nonce,
            )
            assertTrue(
                "Windows NODE_MISSING detected",
                winMissing != null && !winMissing.ready && "NODE_MISSING" == winMissing.code,
            )

            // ConnectRPC 5-byte streaming frame roundtrip (split across chunks) + EndStreamResponse error + header error
            val termMsg = JSONObject()
            termMsg.put("output", RelayCodec.base64Encode("hello-terminal".toByteArray(StandardCharsets.UTF_8)))
            val framed = RemoteByokCoordinator.encodeConnectJsonFrame(
                termMsg.toString().toByteArray(StandardCharsets.UTF_8),
            )
            val acc = RemoteByokCoordinator.ConnectFrameAccumulator()
            assertEq("partial chunk emits 0 frames", 0, acc.feed(framed.copyOfRange(0, 7)).size)
            val frames = acc.feed(framed.copyOfRange(7, framed.size))
            assertEq("completing chunk emits 1 frame", 1, frames.size)
            assertEq(
                "extracted base64 terminal text",
                "hello-terminal",
                RemoteByokCoordinator.extractTerminalOutputText(frames[0]),
            )

            val endErrJson = "{\"error\":{\"code\":\"permission_denied\",\"message\":\"blocked by relay\"}}"
                .toByteArray(StandardCharsets.UTF_8)
            val endFrame = ByteArray(5 + endErrJson.size)
            endFrame[0] = 0x02
            endFrame[1] = ((endErrJson.size ushr 24) and 0xFF).toByte()
            endFrame[2] = ((endErrJson.size ushr 16) and 0xFF).toByte()
            endFrame[3] = ((endErrJson.size ushr 8) and 0xFF).toByte()
            endFrame[4] = (endErrJson.size and 0xFF).toByte()
            System.arraycopy(endErrJson, 0, endFrame, 5, endErrJson.size)
            val endDecoded = acc.feedFrames(endFrame)
            assertEq("EndStreamResponse frame emitted", 1, endDecoded.size)
            assertTrue("EndStreamResponse flagged", endDecoded[0].isEndStream())
            val endErr = RemoteByokCoordinator.parseEndStreamErrorOutcome(endDecoded[0].json)
            assertTrue("EndStreamResponse error parsed with boqBlocked", endErr != null && !endErr.ready && endErr.boqBlocked)

            val errHdrs = HashMap<String, String>()
            errHdrs["x-http-status"] = "403"
            val hdrErr = RemoteByokCoordinator.parseStreamHeaderErrorOutcome(
                errHdrs,
                "{\"code\":\"permission_denied\",\"message\":\"forbidden\"}".toByteArray(StandardCharsets.UTF_8),
            )
            assertTrue("Stream chunk header 403 error parsed with boqBlocked", hdrErr != null && !hdrErr.ready && hdrErr.boqBlocked)

            // Monotonic sessionGen invalidation on disconnect/switch
            val connectedRef = AtomicReference("pc-A")
            val coord = RemoteByokCoordinator(
                null,
                null,
                object : RemoteByokCoordinator.StateCallback {
                    override fun getConnectedDesktopUuid(): String = connectedRef.get()
                    override fun onByokStateChanged(stateJson: String, triggerUserStatusRefresh: Boolean) {}
                    override fun onByokRequestResult(requestId: String, stateJson: String, triggerUserStatusRefresh: Boolean) {}
                },
            )
            try {
                val gen0 = coord.getSessionGenerationForTest()
                assertFalse("current gen & target valid", coord.isStaleGeneration(gen0, "pc-A"))
                connectedRef.set("pc-B")
                assertTrue("target mismatch is stale", coord.isStaleGeneration(gen0, "pc-A"))
                coord.resetOnDisconnectOrSwitch("pc-A")
                assertTrue("generation incremented on reset", coord.getSessionGenerationForTest() > gen0)
                assertTrue("old generation is stale even if same uuid", coord.isStaleGeneration(gen0, "pc-B"))
            } finally {
                coord.destroy("pc-B")
            }

            // Boq relay blocking detection
            assertTrue(
                "403 detected as Boq blocked",
                RemoteByokCoordinator.isBoqBlockedResult(RemoteRelayClient.UnaryResult.error(403, 7, "PERMISSION_DENIED")),
            )
            assertTrue(
                "404 detected as Boq blocked",
                RemoteByokCoordinator.isBoqBlockedResult(RemoteRelayClient.UnaryResult.error(404, 5, "NOT_FOUND")),
            )
            assertTrue(
                "501 UNIMPLEMENTED detected as Boq blocked",
                RemoteByokCoordinator.isBoqBlockedResult(RemoteRelayClient.UnaryResult.error(501, 12, "UNIMPLEMENTED")),
            )
            assertFalse(
                "Desktop enterprise gateway pin is NOT Boq blocked",
                RemoteByokCoordinator.isBoqBlockedResult(
                    RemoteRelayClient.UnaryResult.error(
                        403, 7, "the Cloud Code URL cannot be changed while an enterprise gateway is configured",
                    ),
                ),
            )
            assertFalse(
                "503 offline is NOT Boq blocked",
                RemoteByokCoordinator.isBoqBlockedResult(RemoteRelayClient.UnaryResult.error(503, 14, "UNAVAILABLE")),
            )

            // Secret redaction in diagnostics
            val rawErr = "Failed http://192.168.1.5:45271/cloudcode/deadbeefsecret Authorization: Bearer ya29.abc1234567890 key=sk-secretkey12345678"
            val redacted = RemoteByokCoordinator.redactDiagnosticMessage(rawErr, "deadbeefsecret")
            assertFalse("LAN token redacted", redacted.contains("deadbeefsecret"))
            assertFalse("Bearer token redacted", redacted.contains("ya29.abc1234567890"))
            assertFalse("API key redacted", redacted.contains("sk-secretkey12345678"))

            // Model counting (including effort variants)
            val cfg = JSONObject()
            cfg.put("schemaVersion", 2)
            cfg.put("enabled", true)
            cfg.put("multiProviderMode", false)
            cfg.put("activeProfileId", "p1")
            val profiles = JSONArray()
            val p1 = JSONObject()
            p1.put("id", "p1")
            p1.put("name", "OpenAI")
            p1.put("providerId", "openai")
            p1.put("wireProtocol", "openai")
            p1.put("apiKey", "sk-test-1234567890")
            p1.put("baseUrl", "https://api.openai.com/v1")
            p1.put("enabled", true)
            p1.put("priority", 1)
            val models = JSONArray()
            val m1 = JSONObject()
            m1.put("modelId", "o4-mini")
            m1.put("enabled", true)
            m1.put("supportedEfforts", JSONArray().put("low").put("medium").put("high"))
            models.put(m1)
            val m2 = JSONObject()
            m2.put("modelId", "gpt-4.1")
            m2.put("enabled", true)
            models.put(m2)
            p1.put("models", models)
            profiles.put(p1)
            cfg.put("profiles", profiles)
            assertEq(
                "3 effort variants + 1 plain model = 4 active BYOK models",
                4,
                RemoteByokCoordinator.countActiveByokModelsFromConfig(cfg, null, System.currentTimeMillis()),
            )
        }

        @Throws(Exception::class)
        private fun testLanServerHardeningAndLimits() {
            // Local interface bind address resolution
            val lo = RemoteByokLanServer.resolveLocalBindAddress("127.0.0.1")
            assertTrue("127.0.0.1 resolves to loopback InetAddress", lo != null && lo.isLoopbackAddress)
            val lh = RemoteByokLanServer.resolveLocalBindAddress("localhost")
            assertTrue("localhost resolves to loopback InetAddress", lh != null && lh.isLoopbackAddress)
            assertNull(
                "non-local hostname falls back to null (0.0.0.0)",
                RemoteByokLanServer.resolveLocalBindAddress("pixel-9.tailnet.ts.net"),
            )

            val delegateCalls = AtomicInteger(0)
            val server = RemoteByokLanServer(
                InetAddress.getByName("127.0.0.1"),
                RemoteByokLanServer.RequestDelegate { _, _, _, _, _, clientOut ->
                    delegateCalls.incrementAndGet()
                    val ok = "{\"ok\":true}".toByteArray(StandardCharsets.UTF_8)
                    val wire = "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: " +
                        "${ok.size}\r\nConnection: close\r\n\r\n"
                    clientOut.write(wire.toByteArray(StandardCharsets.US_ASCII))
                    clientOut.write(ok)
                    clientOut.flush()
                },
            )
            server.setPreAuthHeaderDeadlineMsForTest(350)

            try {
                val port = server.start()
                val token = server.getActiveToken()

                // 1. Fixed Content-Length > MAX_BODY_BYTES -> 413
                val overMax = RemoteByokLanServer.MAX_BODY_BYTES.toLong() + 1L
                val rFixed413 = sendRawHttp(
                    port,
                    "POST /cloudcode/$token/v1internal:generateContent HTTP/1.1\r\n" +
                        "Host: 127.0.0.1:$port\r\nContent-Type: application/json\r\n" +
                        "Content-Length: $overMax\r\n\r\n",
                )
                assertTrue("fixed Content-Length > MAX_BODY_BYTES returns 413", rFixed413.startsWith("HTTP/1.1 413 "))

                // 2. Chunked body > MAX_BODY_BYTES -> 413
                val rChunk413 = sendRawHttp(
                    port,
                    "POST /cloudcode/$token/v1internal:generateContent HTTP/1.1\r\n" +
                        "Host: 127.0.0.1:$port\r\nContent-Type: application/json\r\n" +
                        "Transfer-Encoding: chunked\r\n\r\n4000001\r\n",
                )
                assertTrue("chunked body > MAX_BODY_BYTES returns 413", rChunk413.startsWith("HTTP/1.1 413 "))

                // 3. Chunk-size 64-bit signed-long overflow -> 413 (not NegativeArraySizeException)
                val rChunkOverflow = sendRawHttp(
                    port,
                    "POST /cloudcode/$token/v1internal:generateContent HTTP/1.1\r\n" +
                        "Host: 127.0.0.1:$port\r\nContent-Type: application/json\r\n" +
                        "Transfer-Encoding: chunked\r\n\r\n1\r\na\r\n7fffffffffffffff\r\n",
                )
                assertTrue("chunk-size signed-long overflow returns 413", rChunkOverflow.startsWith("HTTP/1.1 413 "))

                // 4. Negative chunk size -> 400
                val rNegChunk = sendRawHttp(
                    port,
                    "POST /cloudcode/$token/v1internal:generateContent HTTP/1.1\r\n" +
                        "Host: 127.0.0.1:$port\r\nContent-Type: application/json\r\n" +
                        "Transfer-Encoding: chunked\r\n\r\n-5\r\n",
                )
                assertTrue("negative chunk size returns 400", rNegChunk.startsWith("HTTP/1.1 400 "))

                // 5. Unbounded chunked trailers (> MAX_HEADERS) -> 400
                val trailerReq = StringBuilder()
                trailerReq.append("POST /cloudcode/").append(token).append("/v1internal:generateContent HTTP/1.1\r\n")
                    .append("Host: 127.0.0.1:").append(port).append("\r\n")
                    .append("Content-Type: application/json\r\n")
                    .append("Transfer-Encoding: chunked\r\n\r\n")
                    .append("0\r\n")
                for (i in 0 until 135) {
                    trailerReq.append("X-Trailer-").append(i).append(": val\r\n")
                }
                trailerReq.append("\r\n")
                val rTrailers = sendRawHttp(port, trailerReq.toString())
                assertTrue("excessive chunked trailers return 400", rTrailers.startsWith("HTTP/1.1 400 "))

                // 6. Simultaneous Content-Length + Transfer-Encoding: chunked -> 400
                val rClTe = sendRawHttp(
                    port,
                    "POST /cloudcode/$token/v1internal:generateContent HTTP/1.1\r\n" +
                        "Host: 127.0.0.1:$port\r\nContent-Type: application/json\r\n" +
                        "Content-Length: 2\r\nTransfer-Encoding: chunked\r\n\r\n0\r\n\r\n",
                )
                assertTrue("simultaneous CL + TE returns 400", rClTe.startsWith("HTTP/1.1 400 "))

                // 7. Too many headers (> MAX_HEADERS) -> 431
                val hdrReq = StringBuilder()
                hdrReq.append("POST /cloudcode/").append(token).append("/v1internal:generateContent HTTP/1.1\r\n")
                for (i in 0 until 135) {
                    hdrReq.append("X-Hdr-").append(i).append(": v\r\n")
                }
                hdrReq.append("\r\n")
                val r431 = sendRawHttp(port, hdrReq.toString())
                assertTrue("too many headers returns 431", r431.startsWith("HTTP/1.1 431 "))
                assertEq("delegate never invoked on malformed/oversized requests", 0, delegateCalls.get())

                // 8. Slowloris total pre-auth header deadline drops dribbling client
                val t0 = System.nanoTime()
                Socket("127.0.0.1", port).use { slow ->
                    slow.soTimeout = 2000
                    val os = slow.getOutputStream()
                    val input = slow.getInputStream()
                    os.write("POST /cloudcode/".toByteArray(StandardCharsets.US_ASCII))
                    os.flush()
                    var dropped = false
                    for (i in 0 until 15) {
                        Thread.sleep(60L)
                        try {
                            os.write('a'.code)
                            os.flush()
                        } catch (_: IOException) {
                            dropped = true
                            break
                        }
                        if (input.available() > 0 && input.read() == -1) {
                            dropped = true
                            break
                        }
                    }
                    if (!dropped) {
                        var r = -1
                        try {
                            r = input.read()
                        } catch (_: IOException) {
                        }
                        dropped = (r == -1)
                    }
                    val elapsedMs = (System.nanoTime() - t0) / 1_000_000L
                    assertTrue("slowloris client dropped by absolute pre-auth deadline", dropped)
                    assertTrue("slowloris dropped well within bounded window (<2500ms)", elapsedMs < 2500L)
                }

                // 9. Bounded concurrency pool & clean stop() under active sockets
                server.setPreAuthHeaderDeadlineMsForTest(5_000)
                val held = ArrayList<Socket>()
                try {
                    for (i in 0 until RemoteByokLanServer.MAX_CONCURRENT_CONNECTIONS + 6) {
                        val s = Socket("127.0.0.1", port)
                        s.soTimeout = 500
                        held.add(s)
                    }
                    // Extra sockets beyond MAX_CONCURRENT_CONNECTIONS must be rejected/closed quickly
                    Thread.sleep(120L)
                    var closedByServer = 0
                    for (s in held) {
                        try {
                            if (s.getInputStream().read() == -1) {
                                closedByServer++
                            }
                        } catch (_: SocketTimeoutException) {
                            // One of the <= MAX_CONCURRENT_CONNECTIONS active sockets
                        } catch (_: IOException) {
                            closedByServer++
                        }
                    }
                    assertTrue("saturation rejected excess connections ($closedByServer)", closedByServer >= 1)

                    // Calling stop() while sockets are active must terminate cleanly without hanging
                    val stopStart = System.nanoTime()
                    server.stop()
                    val stopMs = (System.nanoTime() - stopStart) / 1_000_000L
                    assertFalse("server not running after stop()", server.isRunning())
                    assertTrue("stop() completed promptly (<2000ms)", stopMs < 2000L)
                } finally {
                    for (s in held) {
                        try { s.close() } catch (_: Throwable) {}
                    }
                }
            } finally {
                server.stop()
            }
        }

        @Throws(Exception::class)
        private fun testCoordinatorLifecycleAndFailureCleanup() {
            val connectedRef = AtomicReference("pc-A")
            val lastResult = AtomicReference("")
            val injectedLan = RemoteByokLanServer(
                InetAddress.getByName("127.0.0.1"),
                RemoteByokLanServer.RequestDelegate { _, _, _, _, _, _ -> },
            )
            val coord = RemoteByokCoordinator(
                null,
                null,
                object : RemoteByokCoordinator.StateCallback {
                    override fun getConnectedDesktopUuid(): String = connectedRef.get()
                    override fun onByokStateChanged(stateJson: String, triggerUserStatusRefresh: Boolean) {}
                    override fun onByokRequestResult(requestId: String, stateJson: String, triggerUserStatusRefresh: Boolean) {
                        lastResult.set(stateJson)
                    }
                },
                injectedLan,
            )
            try {
                // 1. finishEnableFailure() must stop an already-started lanServer so no bridge leaks
                val port = injectedLan.start()
                assertTrue("lanServer started before failure", injectedLan.isRunning() && port > 0)
                val tok = injectedLan.getActiveToken()
                assertFalse("token non-empty while running", tok.isEmpty())
                val gen = coord.getSessionGenerationForTest()
                coord.finishEnableFailure("req-fail", "Simulated exception after start()", false, gen, 0L)
                assertFalse("finishEnableFailure stopped lanServer", injectedLan.isRunning())
                assertFalse("busy flag cleared after failure", coord.isBusyForTest())

                // 2. resetOnDisconnectOrSwitch() stops lanServer and clears busy state for Desktop B
                injectedLan.start()
                assertTrue("lanServer restarted", injectedLan.isRunning())
                connectedRef.set("pc-B")
                coord.resetOnDisconnectOrSwitch("pc-A")
                assertFalse("resetOnDisconnectOrSwitch stopped lanServer", injectedLan.isRunning())
                assertFalse("resetOnDisconnectOrSwitch cleared busy state", coord.isBusyForTest())
                assertTrue("sessionGen advanced on switch", coord.getSessionGenerationForTest() > gen)

                // 3. destroy() followed by enableAsync / disableAsync never throws or wedges busy state
                coord.destroy("pc-B")
                coord.enableAsync(null, "req-after-destroy")
                assertFalse("busy remains false after enableAsync on destroyed coordinator", coord.isBusyForTest())
                assertTrue("enableAsync after destroy reports closed session", lastResult.get().contains("\"ok\":false"))
                coord.disableAsync("req-dis-after-destroy")
                assertFalse("busy remains false after disableAsync on destroyed coordinator", coord.isBusyForTest())
            } finally {
                coord.destroy("pc-B")
            }
        }

        @Throws(Exception::class)
        private fun testRemoteDesktopAiConfigClientAndBridge() {
            // 1. RemoteWorkspaceBridge token-gating across all 5 Desktop BYOK config methods
            val loadCalls = AtomicInteger(0)
            val saveCalls = AtomicInteger(0)
            val fetchCalls = AtomicInteger(0)
            val testCalls = AtomicInteger(0)
            val bridge = RemoteWorkspaceBridge(
                byokDelegate = null,
                bridgeToken = "tok-remote-desktop-byok-987654",
                desktopAiDelegate = object : RemoteWorkspaceBridge.DesktopAiBridgeDelegate {
                    override fun getCachedDesktopAiConfigJson(): String =
                        "{\"ok\":true,\"loaded\":true,\"supported\":true}"

                    override fun loadDesktopAiConfigAsync(requestId: String?) {
                        loadCalls.incrementAndGet()
                    }

                    override fun saveDesktopAiConfigAsync(
                        requestId: String?,
                        configJson: String?,
                        slotMapJson: String?,
                    ) {
                        saveCalls.incrementAndGet()
                    }

                    override fun fetchDesktopAiModelsAsync(
                        requestId: String?,
                        providerId: String?,
                        baseUrl: String?,
                        apiKey: String?,
                        wireProtocol: String?,
                    ) {
                        fetchCalls.incrementAndGet()
                    }

                    override fun testDesktopAiProfileAsync(
                        requestId: String?,
                        profileId: String?,
                        providerId: String?,
                        baseUrl: String?,
                        apiKey: String?,
                        wireProtocol: String?,
                    ) {
                        testCalls.incrementAndGet()
                    }
                },
            )

            assertTrue(
                "getCachedRemoteDesktopAiConfig rejects null token",
                bridge.getCachedRemoteDesktopAiConfig(null).contains("\"ok\":false"),
            )
            assertTrue(
                "getCachedRemoteDesktopAiConfig rejects wrong token",
                bridge.getCachedRemoteDesktopAiConfig("wrong").contains("\"ok\":false"),
            )
            bridge.loadRemoteDesktopAiConfigAsync("wrong", "r1")
            bridge.saveRemoteDesktopAiConfigAsync("wrong", "r2", "{}", "{}")
            bridge.fetchRemoteDesktopAiModelsAsync("wrong", "r3", "openai", "https://api.openai.com/v1", "sk-x", "openai")
            bridge.testRemoteDesktopAiProfileAsync("wrong", "r4", "p1", "openai", "https://api.openai.com/v1", "sk-x", "openai")
            assertEq("unauthorized load blocked", 0, loadCalls.get())
            assertEq("unauthorized save blocked", 0, saveCalls.get())
            assertEq("unauthorized fetch blocked", 0, fetchCalls.get())
            assertEq("unauthorized test blocked", 0, testCalls.get())

            assertTrue(
                "authorized getCachedRemoteDesktopAiConfig succeeds",
                bridge.getCachedRemoteDesktopAiConfig("tok-remote-desktop-byok-987654").contains("\"loaded\":true"),
            )
            bridge.loadRemoteDesktopAiConfigAsync("tok-remote-desktop-byok-987654", "r1")
            bridge.saveRemoteDesktopAiConfigAsync("tok-remote-desktop-byok-987654", "r2", "{}", "{}")
            bridge.fetchRemoteDesktopAiModelsAsync("tok-remote-desktop-byok-987654", "r3", "openai", "https://api.openai.com/v1", "sk-x", "openai")
            bridge.testRemoteDesktopAiProfileAsync("tok-remote-desktop-byok-987654", "r4", "p1", "openai", "https://api.openai.com/v1", "sk-x", "openai")
            assertEq("authorized load called", 1, loadCalls.get())
            assertEq("authorized save called", 1, saveCalls.get())
            assertEq("authorized fetch called", 1, fetchCalls.get())
            assertEq("authorized test called", 1, testCalls.get())

            // 2. Metadata validation: rejects path traversal & arbitrary non-byok filenames
            assertNull(
                "path traversal in byokConfigPath rejected",
                RemoteDesktopAiConfigClient.parseRemoteMetadata(
                    "pc-1",
                    "{\"format\":\"paragrav-desktop-remote-v1\",\"byokConfigPath\":\"C:\\\\Paragrav\\\\..\\\\Windows\\\\byok-config.json\",\"gatewayPort\":45260}",
                    true,
                ),
            )
            assertNull(
                "arbitrary non-byok filename rejected",
                RemoteDesktopAiConfigClient.parseRemoteMetadata(
                    "pc-1",
                    "{\"format\":\"paragrav-desktop-remote-v1\",\"byokConfigPath\":\"C:\\\\Paragrav\\\\config\\\\secrets.json\",\"gatewayPort\":45260}",
                    true,
                ),
            )
            assertFalse(
                "Windows UNC backslash path rejected",
                RemoteDesktopAiConfigClient.isValidByokConfigPath("\\\\evil-smb\\share\\byok-config.json"),
            )
            assertFalse(
                "Windows UNC forward-slash path rejected",
                RemoteDesktopAiConfigClient.isValidByokConfigPath("//evil-smb/share/byok-config.json"),
            )
            assertFalse(
                "Windows device namespace path rejected",
                RemoteDesktopAiConfigClient.isValidByokConfigPath("\\\\?\\C:\\Paragrav\\config\\byok-config.json"),
            )
            assertFalse(
                "relative nested path rejected",
                RemoteDesktopAiConfigClient.isValidByokConfigPath("config/byok-config.json"),
            )
            assertFalse(
                "bare filename rejected",
                RemoteDesktopAiConfigClient.isValidByokConfigPath("byok-config.json"),
            )
            assertTrue(
                "local Windows absolute path accepted",
                RemoteDesktopAiConfigClient.isValidByokConfigPath("C:\\Users\\Alice\\Paragrav\\config\\byok-config.json"),
            )
            assertTrue(
                "local POSIX absolute path accepted",
                RemoteDesktopAiConfigClient.isValidByokConfigPath("/home/alice/.local/share/Paragrav/config/byok-config.json"),
            )
            assertEq(
                "deriveParagravDataDir Windows",
                "C:\\Users\\Alice\\AppData\\Local\\Paragrav",
                RemoteDesktopAiConfigClient.deriveParagravDataDir(
                    "C:\\Users\\Alice\\AppData\\Local\\Paragrav\\home\\.gemini\\antigravity-app",
                    true,
                ),
            )
            assertEq(
                "deriveParagravDataDir Windows v2.42.0 scratch dir",
                "C:\\Users\\Alice\\AppData\\Local\\Paragrav",
                RemoteDesktopAiConfigClient.deriveParagravDataDir(
                    "C:\\Users\\Alice\\AppData\\Local\\Paragrav\\home\\.gemini\\antigravity-app\\scratch",
                    true,
                ),
            )
            assertEq(
                "deriveParagravDataDir POSIX v2.42.0 scratch dir",
                "/home/alice/.local/share/Paragrav",
                RemoteDesktopAiConfigClient.deriveParagravDataDir(
                    "/home/alice/.local/share/Paragrav/home/.gemini/antigravity-app/scratch",
                    false,
                ),
            )
            val winCandidates = RemoteDesktopAiConfigClient.resolveCandidateMetaDirs(
                "C:\\Users\\Alice\\AppData\\Local\\Paragrav\\home\\.gemini\\antigravity-app\\scratch",
                true,
            )
            assertEq("Windows scratch resolves 3 candidate metadata dirs", 3, winCandidates.size)
            assertEq("candidate[0] is scratch", "C:\\Users\\Alice\\AppData\\Local\\Paragrav\\home\\.gemini\\antigravity-app\\scratch", winCandidates[0])
            assertEq("candidate[1] is antigravity-app", "C:\\Users\\Alice\\AppData\\Local\\Paragrav\\home\\.gemini\\antigravity-app", winCandidates[1])
            assertEq("candidate[2] is .gemini", "C:\\Users\\Alice\\AppData\\Local\\Paragrav\\home\\.gemini", winCandidates[2])
            assertFalse(
                "UNSUPPORTED_DESKTOP_MSG must not mention syncing Android API Keys",
                RemoteDesktopAiConfigClient.UNSUPPORTED_DESKTOP_MSG.contains("Android API Keys", ignoreCase = true),
            )

            // 3. SSRF protection on test/fetch endpoints
            assertTrue(
                "127.0.0.1 blocked from remote test",
                RemoteDesktopAiConfigClient.checkRemoteTestUrlBlocked("http://127.0.0.1:45260/v1") != null,
            )
            assertTrue(
                "localhost blocked from remote test",
                RemoteDesktopAiConfigClient.checkRemoteTestUrlBlocked("http://localhost:11434/v1") != null,
            )
            assertTrue(
                "link-local metadata IP blocked from remote test",
                RemoteDesktopAiConfigClient.checkRemoteTestUrlBlocked("http://169.254.169.254/latest/meta-data") != null,
            )
            assertTrue(
                "decimal IPv4 loopback blocked from remote test",
                RemoteDesktopAiConfigClient.checkRemoteTestUrlBlocked("http://2130706433:45260/v1") != null,
            )
            assertTrue(
                "hex IPv4 loopback blocked from remote test",
                RemoteDesktopAiConfigClient.checkRemoteTestUrlBlocked("http://0x7f000001:45260/v1") != null,
            )
            assertTrue(
                "octal IPv4 loopback blocked from remote test",
                RemoteDesktopAiConfigClient.checkRemoteTestUrlBlocked("http://0177.0.0.1:45260/v1") != null,
            )
            assertTrue(
                "IPv6-mapped hex loopback blocked from remote test",
                RemoteDesktopAiConfigClient.checkRemoteTestUrlBlocked("http://[::ffff:7f00:1]:45260/v1") != null,
            )
            assertNull(
                "cloud HTTPS endpoint allowed",
                RemoteDesktopAiConfigClient.checkRemoteTestUrlBlocked("https://api.openai.com/v1"),
            )

            // 3b. Live HTTP 302 redirect SSRF defense: fetchModelsFromProviderNoRedirects must NEVER follow 302 -> loopback trap
            val trapHits = AtomicInteger(0)
            val trapServer = ServerSocket(0, 4, InetAddress.getByName("127.0.0.1"))
            val redirServer = ServerSocket(0, 4, InetAddress.getByName("127.0.0.1"))
            val trapThread = Thread {
                try {
                    while (!trapServer.isClosed) {
                        val s = trapServer.accept()
                        trapHits.incrementAndGet()
                        try {
                            s.getOutputStream().write(
                                "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: 11\r\nConnection: close\r\n\r\n{\"data\":[]}"
                                    .toByteArray(StandardCharsets.UTF_8),
                            )
                            s.getOutputStream().flush()
                        } finally {
                            try { s.close() } catch (_: Throwable) {}
                        }
                    }
                } catch (_: Throwable) {
                }
            }.apply { isDaemon = true; start() }
            val redirThread = Thread {
                try {
                    while (!redirServer.isClosed) {
                        val s = redirServer.accept()
                        try {
                            s.soTimeout = 1000
                            val buf = ByteArray(1024)
                            try { s.getInputStream().read(buf) } catch (_: Throwable) {}
                            val loc = "http://127.0.0.1:${trapServer.localPort}/v1/models"
                            val resp = "HTTP/1.1 302 Found\r\nLocation: $loc\r\nContent-Length: 0\r\nConnection: close\r\n\r\n"
                            s.getOutputStream().write(resp.toByteArray(StandardCharsets.UTF_8))
                            s.getOutputStream().flush()
                        } finally {
                            try { s.close() } catch (_: Throwable) {}
                        }
                    }
                } catch (_: Throwable) {
                }
            }.apply { isDaemon = true; start() }
            try {
                val redirRes = JSONObject(
                    AiModelManager.fetchModelsFromProviderNoRedirects(
                        "openai",
                        "http://127.0.0.1:${redirServer.localPort}/v1",
                        "sk-test-key",
                        "openai",
                    ),
                )
                assertFalse("302 redirect rejected by fetchModelsFromProviderNoRedirects", redirRes.getBoolean("ok"))
                assertEq("302 redirect status reported", 302, redirRes.optInt("status", -1))
                assertTrue(
                    "302 redirect error explains redirects disabled",
                    redirRes.optString("error", "").contains("Redirects are disabled"),
                )
                assertEq("loopback trap server NEVER contacted via redirect", 0, trapHits.get())
            } finally {
                try { redirServer.close() } catch (_: Throwable) {}
                try { trapServer.close() } catch (_: Throwable) {}
                trapThread.interrupt()
                redirThread.interrupt()
            }

            // 4. End-to-end discovery, chunked ReadFile, save (WriteFile + SetCloudCodeURL), and disable reset
            val winStandalone = "C:\\Users\\Alice\\AppData\\Local\\Paragrav\\home\\.gemini\\antigravity-app"
            val winMetaUri = "file:///C:/Users/Alice/AppData/Local/Paragrav/home/.gemini/antigravity-app/paragrav-desktop-remote.json"
            val winByokPath = "C:\\Users\\Alice\\AppData\\Local\\Paragrav\\config\\byok-config.json"
            val winByokUri = "file:///C:/Users/Alice/AppData/Local/Paragrav/config/byok-config.json"
            val initialByokBytes = (
                "{\"format\":\"agy-byok-desktop-state-v1\",\"version\":1,\"config\":{" +
                    "\"schemaVersion\":2,\"enabled\":true,\"activeProfileId\":\"prof_d1\",\"profiles\":[{" +
                    "\"id\":\"prof_d1\",\"name\":\"Desktop OpenAI\",\"providerId\":\"openai\"," +
                    "\"apiKey\":\"sk-desktop-secret-1111\",\"baseUrl\":\"https://api.openai.com/v1\"," +
                    "\"wireProtocol\":\"openai\",\"enabled\":true,\"models\":[{\"modelId\":\"gpt-4.1\",\"displayName\":\"GPT-4.1\",\"enabled\":true}]" +
                    "}]},\"slotMap\":{\"prof_d1::gpt-4.1\":1505}}"
                ).toByteArray(StandardCharsets.UTF_8)

            val writtenByokJson = AtomicReference("")
            val lastCloudCodeUrl = AtomicReference("")
            var boqBlockSetCloudCode = false

            val fakeRpc = object : RemoteDesktopAiConfigClient.RelayRpcInvoker {
                override fun proxyUnary(
                    targetUuid: String,
                    rpcPath: String,
                    headers: Map<String, String>,
                    body: ByteArray,
                    timeoutMs: Int,
                ): RemoteRelayClient.UnaryResult {
                    val req = JSONObject(String(body, StandardCharsets.UTF_8))
                    return when (rpcPath) {
                        RemoteByokCoordinator.RPC_GET_STANDALONE_DIR -> {
                            RemoteRelayClient.UnaryResult.success(
                                JSONObject().put("standaloneDir", winStandalone).toString().toByteArray(StandardCharsets.UTF_8),
                                emptyMap(),
                            )
                        }
                        RemoteDesktopAiConfigClient.RPC_READ_FILE -> {
                            val uri = req.optString("uri", "")
                            if (uri == winMetaUri) {
                                val meta = JSONObject()
                                    .put("format", "paragrav-desktop-remote-v1")
                                    .put("product", "Paragrav Desktop")
                                    .put("byokConfigPath", winByokPath)
                                    .put("gatewayPort", 45260)
                                    .put("platform", "windows")
                                RemoteRelayClient.UnaryResult.success(
                                    JSONObject()
                                        .put("content", RelayCodec.base64Encode(meta.toString().toByteArray(StandardCharsets.UTF_8)))
                                        .put("truncated", false)
                                        .toString()
                                        .toByteArray(StandardCharsets.UTF_8),
                                    emptyMap(),
                                )
                            } else if (uri == winByokUri) {
                                // Exercise chunked read (offset=0 -> first 40 bytes truncated=true, offset=40 -> remainder)
                                val off = req.optLong("offset", 0L).toInt()
                                val end = if (off == 0) minOf(40, initialByokBytes.size) else initialByokBytes.size
                                val slice = initialByokBytes.copyOfRange(off, end)
                                RemoteRelayClient.UnaryResult.success(
                                    JSONObject()
                                        .put("content", RelayCodec.base64Encode(slice))
                                        .put("truncated", end < initialByokBytes.size)
                                        .toString()
                                        .toByteArray(StandardCharsets.UTF_8),
                                    emptyMap(),
                                )
                            } else {
                                RemoteRelayClient.UnaryResult.error(404, 5, "file not found")
                            }
                        }
                        RemoteByokCoordinator.RPC_WRITE_FILE -> {
                            assertEq("WriteFile targets Desktop byok-config.json", winByokUri, req.optString("uri", ""))
                            assertTrue("WriteFile sets overwrite=true", req.optBoolean("overwrite", false))
                            val decoded = String(RelayCodec.base64Decode(req.optString("content", "")), StandardCharsets.UTF_8)
                            writtenByokJson.set(decoded)
                            RemoteRelayClient.UnaryResult.success("{}".toByteArray(StandardCharsets.UTF_8), emptyMap())
                        }
                        RemoteByokCoordinator.RPC_SET_CLOUD_CODE_URL -> {
                            lastCloudCodeUrl.set(req.optString("url", ""))
                            if (boqBlockSetCloudCode) {
                                RemoteRelayClient.UnaryResult.error(403, 7, "PERMISSION_DENIED")
                            } else {
                                RemoteRelayClient.UnaryResult.success("{}".toByteArray(StandardCharsets.UTF_8), emptyMap())
                            }
                        }
                        else -> RemoteRelayClient.UnaryResult.error(404, 5, "unknown rpc $rpcPath")
                    }
                }
            }

            val client = RemoteDesktopAiConfigClient(
                rpcInvoker = fakeRpc,
                callback = object : RemoteDesktopAiConfigClient.Callback {
                    override fun getConnectedDesktopUuid(): String = "pc-win-1"
                    override fun getConnectedDesktopName(): String = "Office PC"
                    override fun onDesktopAiConfigChanged(snapshotJson: String, triggerUserStatusRefresh: Boolean) {}
                    override fun onDesktopAiConfigResult(requestId: String, resultJson: String, triggerUserStatusRefresh: Boolean) {}
                    override fun onDesktopAiProfileTestResult(requestId: String, resultJson: String) {}
                },
                providerTester = object : RemoteDesktopAiConfigClient.ProviderTester {
                    override fun fetchModels(providerId: String?, baseUrl: String?, apiKey: String?, wireProtocol: String?): String =
                        "{\"ok\":true,\"models\":[{\"modelId\":\"gpt-4.1\"}]}"
                },
            )
            try {
                val loaded = JSONObject(client.loadDesktopAiConfigSync("pc-win-1"))
                assertTrue("loadDesktopAiConfigSync ok", loaded.getBoolean("ok"))
                assertTrue("loadDesktopAiConfigSync supported", loaded.getBoolean("supported"))
                assertEq("loadDesktopAiConfigSync source", "paragrav_desktop", loaded.getString("source"))
                assertEq("loadDesktopAiConfigSync gatewayPort", 45260, loaded.getInt("gatewayPort"))
                assertEq(
                    "loaded activeProfileId",
                    "prof_d1",
                    loaded.getJSONObject("config").getString("activeProfileId"),
                )
                assertEq("loaded slotMap preserved", 1505, loaded.getJSONObject("slotMap").getInt("prof_d1::gpt-4.1"))

                // Save enabled config -> writes agy-byok-desktop-state-v1 and sets Desktop gateway /cloudcode/s...
                val editedCfg = loaded.getJSONObject("config")
                editedCfg.getJSONArray("profiles").getJSONObject(0).put("name", "Desktop OpenAI Edited")
                val savedRes = JSONObject(client.saveDesktopAiConfigSync("pc-win-1", editedCfg.toString(), null))
                assertTrue("saveDesktopAiConfigSync ok", savedRes.getBoolean("ok"))
                assertTrue("saveDesktopAiConfigSync saved", savedRes.getBoolean("saved"))
                assertTrue("saveDesktopAiConfigSync cloudCodeSynced", savedRes.getBoolean("cloudCodeSynced"))
                val diskObj = JSONObject(writtenByokJson.get())
                assertEq("disk envelope format", "agy-byok-desktop-state-v1", diskObj.getString("format"))
                assertEq("disk slotMap preserved on save", 1505, diskObj.getJSONObject("slotMap").getInt("prof_d1::gpt-4.1"))
                assertTrue(
                    "SetCloudCodeURL targets Desktop gateway /cloudcode/s*",
                    lastCloudCodeUrl.get().startsWith("http://127.0.0.1:45260/cloudcode/s"),
                )

                // Disable BYOK -> resets SetCloudCodeURL to canonical Google URL (NEVER empty string!)
                editedCfg.put("enabled", false)
                val disabledRes = JSONObject(client.saveDesktopAiConfigSync("pc-win-1", editedCfg.toString(), null))
                assertTrue("disable save ok", disabledRes.getBoolean("ok"))
                assertEq(
                    "disable resets SetCloudCodeURL to canonical Google URL",
                    RemoteByokCoordinator.DEFAULT_CLOUDCODE_RESET_URL,
                    lastCloudCodeUrl.get(),
                )

                // Boq-blocked SetCloudCodeURL still succeeds with cloudCodeSynced=false & syncNote
                boqBlockSetCloudCode = true
                editedCfg.put("enabled", true)
                val boqRes = JSONObject(client.saveDesktopAiConfigSync("pc-win-1", editedCfg.toString(), null))
                assertTrue("boq-blocked save still ok", boqRes.getBoolean("ok"))
                assertTrue("boq-blocked save still saved", boqRes.getBoolean("saved"))
                assertFalse("boq-blocked cloudCodeSynced=false", boqRes.getBoolean("cloudCodeSynced"))
                assertTrue("boq-blocked returns syncNote", boqRes.optString("syncNote", "").isNotEmpty())

                // SSRF check via testOrFetchModelsSync
                val blockedTest = JSONObject(
                    client.testOrFetchModelsSync("custom", "http://127.0.0.1:45260/v1", "sk-x", "openai"),
                )
                assertFalse("loopback test blocked", blockedTest.getBoolean("ok"))
                val allowedTest = JSONObject(
                    client.testOrFetchModelsSync("openai", "https://api.openai.com/v1", "sk-x", "openai"),
                )
                assertTrue("https provider test allowed", allowedTest.getBoolean("ok"))

                // clearSession wipes cached state
                client.clearSession()
                val afterClear = JSONObject(client.getCachedStateJson())
                assertFalse("clearSession resets loaded=false", afterClear.getBoolean("loaded"))
            } finally {
                client.destroy()
            }

            // 4b. Real v2.42.0 Windows language_server.exe: GetStandaloneDir returns ...\antigravity-app\scratch,
            //     ReadFile returns HTTP 500 {"code":"unknown","message":"failed to stat file before reading: ..."} for missing files,
            //     and already-installed Paragrav Desktop placed paragrav-desktop-remote.json in parent antigravity-app\.
            val winScratchDir = "C:\\Users\\Administrator\\AppData\\Local\\Paragrav\\home\\.gemini\\antigravity-app\\scratch"
            val winScratchMetaUri = "file:///C:/Users/Administrator/AppData/Local/Paragrav/home/.gemini/antigravity-app/scratch/paragrav-desktop-remote.json"
            val winParentMetaUri = "file:///C:/Users/Administrator/AppData/Local/Paragrav/home/.gemini/antigravity-app/paragrav-desktop-remote.json"
            val winRealByokPath = "C:\\Users\\Administrator\\AppData\\Local\\Paragrav\\config\\byok-config.json"
            val winRealByokUri = "file:///C:/Users/Administrator/AppData/Local/Paragrav/config/byok-config.json"
            val readUrisSeen = ArrayList<String>()
            val scratchWritten = AtomicReference("")
            val scratchCloudUrl = AtomicReference("")
            val scratchExistingClient = RemoteDesktopAiConfigClient(
                rpcInvoker = object : RemoteDesktopAiConfigClient.RelayRpcInvoker {
                    override fun proxyUnary(
                        targetUuid: String,
                        rpcPath: String,
                        headers: Map<String, String>,
                        body: ByteArray,
                        timeoutMs: Int,
                    ): RemoteRelayClient.UnaryResult {
                        val req = JSONObject(String(body, StandardCharsets.UTF_8))
                        return when (rpcPath) {
                            RemoteByokCoordinator.RPC_GET_STANDALONE_DIR -> RemoteRelayClient.UnaryResult.success(
                                JSONObject().put("standaloneDir", winScratchDir).toString().toByteArray(StandardCharsets.UTF_8),
                                emptyMap(),
                            )
                            RemoteDesktopAiConfigClient.RPC_READ_FILE -> {
                                val uri = req.optString("uri", "")
                                readUrisSeen.add(uri)
                                assertFalse("ReadFile URI must NEVER have double slash in path: $uri", uri.substringAfter("file:///").contains("//"))
                                when (uri) {
                                    winScratchMetaUri -> RemoteRelayClient.UnaryResult.error(
                                        500,
                                        2,
                                        "{\"code\":\"unknown\",\"message\":\"failed to stat file before reading: GetFileAttributesEx C:\\\\Users\\\\Administrator\\\\AppData\\\\Local\\\\Paragrav\\\\home\\\\.gemini\\\\antigravity-app\\\\scratch\\\\paragrav-desktop-remote.json: The system cannot find the file specified.\"}",
                                    )
                                    winParentMetaUri -> {
                                        val meta = JSONObject()
                                            .put("format", "paragrav-desktop-remote-v1")
                                            .put("product", "Paragrav Desktop")
                                            .put("byokConfigPath", winRealByokPath)
                                            .put("gatewayPort", 45260)
                                            .put("platform", "windows")
                                        RemoteRelayClient.UnaryResult.success(
                                            JSONObject()
                                                .put("content", RelayCodec.base64Encode(meta.toString().toByteArray(StandardCharsets.UTF_8)))
                                                .put("language", "LANGUAGE_JSON")
                                                .toString()
                                                .toByteArray(StandardCharsets.UTF_8),
                                            emptyMap(),
                                        )
                                    }
                                    winRealByokUri -> RemoteRelayClient.UnaryResult.success(
                                        JSONObject()
                                            .put("content", RelayCodec.base64Encode(initialByokBytes))
                                            .put("language", "LANGUAGE_JSON")
                                            .toString()
                                            .toByteArray(StandardCharsets.UTF_8),
                                        emptyMap(),
                                    )
                                    else -> RemoteRelayClient.UnaryResult.error(
                                        500,
                                        2,
                                        "{\"code\":\"unknown\",\"message\":\"failed to stat file before reading: unexpected $uri\"}",
                                    )
                                }
                            }
                            RemoteByokCoordinator.RPC_WRITE_FILE -> {
                                assertEq("WriteFile targets Desktop byok-config.json", winRealByokUri, req.optString("uri", ""))
                                scratchWritten.set(String(RelayCodec.base64Decode(req.optString("content", "")), StandardCharsets.UTF_8))
                                RemoteRelayClient.UnaryResult.success("{}".toByteArray(StandardCharsets.UTF_8), emptyMap())
                            }
                            RemoteByokCoordinator.RPC_SET_CLOUD_CODE_URL -> {
                                scratchCloudUrl.set(req.optString("url", ""))
                                RemoteRelayClient.UnaryResult.success("{}".toByteArray(StandardCharsets.UTF_8), emptyMap())
                            }
                            else -> RemoteRelayClient.UnaryResult.error(404, 5, "unknown rpc $rpcPath")
                        }
                    }
                },
                callback = null,
            )
            try {
                val res = JSONObject(scratchExistingClient.loadDesktopAiConfigSync("desktop-bugkgo7-mighty-vertex"))
                assertTrue("v2.42.0 scratch parent discovery ok", res.getBoolean("ok"))
                assertTrue("v2.42.0 scratch parent discovery supported", res.getBoolean("supported"))
                assertEq("v2.42.0 scratch parent discovery source", "paragrav_desktop", res.getString("source"))
                assertEq("v2.42.0 scratch parent discovery port", 45260, res.getInt("gatewayPort"))
                assertEq("first ReadFile probed scratch metadata", winScratchMetaUri, readUrisSeen[0])
                assertEq("second ReadFile found parent antigravity-app metadata", winParentMetaUri, readUrisSeen[1])
                assertEq("third ReadFile read Desktop byok-config.json", winRealByokUri, readUrisSeen[2])
                val saveRes = JSONObject(
                    scratchExistingClient.saveDesktopAiConfigSync(
                        "desktop-bugkgo7-mighty-vertex",
                        res.getJSONObject("config").toString(),
                        null,
                    ),
                )
                assertTrue("v2.42.0 save ok", saveRes.getBoolean("ok") && saveRes.getBoolean("saved"))
                assertTrue("v2.42.0 save wrote envelope", scratchWritten.get().contains("agy-byok-desktop-state-v1"))
                assertTrue("v2.42.0 save refreshed CloudCodeURL", scratchCloudUrl.get().startsWith("http://127.0.0.1:45260/cloudcode/s"))
            } finally {
                scratchExistingClient.destroy()
            }

            // 4c. Fresh Paragrav Desktop (metadata in scratch\, byok-config.json NOT created yet; localized non-English Windows stat error):
            //     must return supported=true with empty editable config AND create byok-config.json on save.
            val freshWritten = AtomicReference("")
            val freshClient = RemoteDesktopAiConfigClient(
                rpcInvoker = object : RemoteDesktopAiConfigClient.RelayRpcInvoker {
                    override fun proxyUnary(
                        targetUuid: String,
                        rpcPath: String,
                        headers: Map<String, String>,
                        body: ByteArray,
                        timeoutMs: Int,
                    ): RemoteRelayClient.UnaryResult {
                        val req = JSONObject(String(body, StandardCharsets.UTF_8))
                        return when (rpcPath) {
                            RemoteByokCoordinator.RPC_GET_STANDALONE_DIR -> RemoteRelayClient.UnaryResult.success(
                                JSONObject().put("standaloneDir", winScratchDir).toString().toByteArray(StandardCharsets.UTF_8),
                                emptyMap(),
                            )
                            RemoteDesktopAiConfigClient.RPC_READ_FILE -> {
                                when (req.optString("uri", "")) {
                                    winScratchMetaUri -> {
                                        val meta = JSONObject()
                                            .put("format", "paragrav-desktop-remote-v1")
                                            .put("product", "Paragrav Desktop")
                                            .put("byokConfigPath", winRealByokPath)
                                            .put("gatewayPort", 45260)
                                            .put("platform", "windows")
                                        RemoteRelayClient.UnaryResult.success(
                                            JSONObject()
                                                .put("content", RelayCodec.base64Encode(meta.toString().toByteArray(StandardCharsets.UTF_8)))
                                                .toString()
                                                .toByteArray(StandardCharsets.UTF_8),
                                            emptyMap(),
                                        )
                                    }
                                    winRealByokUri -> RemoteRelayClient.UnaryResult.error(
                                        500,
                                        2,
                                        "{\"code\":\"unknown\",\"message\":\"failed to stat file before reading: GetFileAttributesEx C:\\\\Users\\\\Administrator\\\\AppData\\\\Local\\\\Paragrav\\\\config\\\\byok-config.json: Sistem tidak dapat menemukan berkas yang ditentukan.\"}",
                                    )
                                    else -> RemoteRelayClient.UnaryResult.error(404, 5, "not found")
                                }
                            }
                            RemoteByokCoordinator.RPC_WRITE_FILE -> {
                                assertEq("fresh save creates Desktop byok-config.json", winRealByokUri, req.optString("uri", ""))
                                assertTrue("fresh save sets overwrite=true", req.optBoolean("overwrite", false))
                                freshWritten.set(String(RelayCodec.base64Decode(req.optString("content", "")), StandardCharsets.UTF_8))
                                RemoteRelayClient.UnaryResult.success("{}".toByteArray(StandardCharsets.UTF_8), emptyMap())
                            }
                            RemoteByokCoordinator.RPC_SET_CLOUD_CODE_URL ->
                                RemoteRelayClient.UnaryResult.success("{}".toByteArray(StandardCharsets.UTF_8), emptyMap())
                            else -> RemoteRelayClient.UnaryResult.error(404, 5, "unknown rpc $rpcPath")
                        }
                    }
                },
                callback = null,
            )
            try {
                val freshRes = JSONObject(freshClient.loadDesktopAiConfigSync("desktop-fresh"))
                assertTrue("fresh Desktop load ok", freshRes.getBoolean("ok"))
                assertTrue("fresh Desktop without byok-config.json still supported=true", freshRes.getBoolean("supported"))
                assertEq("fresh Desktop has 0 profiles initially", 0, freshRes.getJSONObject("config").getJSONArray("profiles").length())
                val newCfg = JSONObject()
                    .put("schemaVersion", 2)
                    .put("enabled", true)
                    .put("activeProfileId", "prof_new")
                    .put(
                        "profiles",
                        JSONArray().put(
                            JSONObject()
                                .put("id", "prof_new")
                                .put("name", "Fresh Key")
                                .put("providerId", "openai")
                                .put("apiKey", "sk-fresh-12345678")
                                .put("baseUrl", "https://api.openai.com/v1")
                                .put("wireProtocol", "openai")
                                .put("enabled", true)
                                .put("models", JSONArray().put(JSONObject().put("modelId", "gpt-4.1").put("enabled", true))),
                        ),
                    )
                val saveNew = JSONObject(freshClient.saveDesktopAiConfigSync("desktop-fresh", newCfg.toString(), null))
                assertTrue("fresh Desktop first-time save ok", saveNew.getBoolean("ok") && saveNew.getBoolean("saved"))
                assertTrue("fresh Desktop save created byok-config.json payload", freshWritten.get().contains("Fresh Key"))
            } finally {
                freshClient.destroy()
            }

            // 4d. Fallback discovery via deriveParagravDataDir + logs/desktop-runtime.json when metadata files are absent
            val runtimeJsonUri = "file:///C:/Users/Administrator/AppData/Local/Paragrav/logs/desktop-runtime.json"
            val runtimeFallbackClient = RemoteDesktopAiConfigClient(
                rpcInvoker = object : RemoteDesktopAiConfigClient.RelayRpcInvoker {
                    override fun proxyUnary(
                        targetUuid: String,
                        rpcPath: String,
                        headers: Map<String, String>,
                        body: ByteArray,
                        timeoutMs: Int,
                    ): RemoteRelayClient.UnaryResult {
                        val req = JSONObject(String(body, StandardCharsets.UTF_8))
                        return when (rpcPath) {
                            RemoteByokCoordinator.RPC_GET_STANDALONE_DIR -> RemoteRelayClient.UnaryResult.success(
                                JSONObject().put("standaloneDir", winScratchDir).toString().toByteArray(StandardCharsets.UTF_8),
                                emptyMap(),
                            )
                            RemoteDesktopAiConfigClient.RPC_READ_FILE -> {
                                when (req.optString("uri", "")) {
                                    runtimeJsonUri -> RemoteRelayClient.UnaryResult.success(
                                        JSONObject()
                                            .put("content", RelayCodec.base64Encode("{\"gatewayPort\":45999,\"coreVersion\":\"2.42.0\"}".toByteArray(StandardCharsets.UTF_8)))
                                            .toString()
                                            .toByteArray(StandardCharsets.UTF_8),
                                        emptyMap(),
                                    )
                                    else -> RemoteRelayClient.UnaryResult.error(
                                        500,
                                        2,
                                        "{\"code\":\"unknown\",\"message\":\"failed to stat file before reading: missing\"}",
                                    )
                                }
                            }
                            else -> RemoteRelayClient.UnaryResult.error(404, 5, "unknown rpc $rpcPath")
                        }
                    }
                },
                callback = null,
            )
            try {
                val rtRes = JSONObject(runtimeFallbackClient.loadDesktopAiConfigSync("desktop-rt"))
                assertTrue("desktop-runtime.json fallback ok", rtRes.getBoolean("ok"))
                assertTrue("desktop-runtime.json fallback supported=true", rtRes.getBoolean("supported"))
                assertEq("desktop-runtime.json fallback extracts gateway_port", 45999, rtRes.getInt("gatewayPort"))
            } finally {
                runtimeFallbackClient.destroy()
            }

            // 4e. Transient/permission RPC failure during metadata probe returns retryable ok=false (NEVER caches supported=false)
            val errClient = RemoteDesktopAiConfigClient(
                rpcInvoker = object : RemoteDesktopAiConfigClient.RelayRpcInvoker {
                    override fun proxyUnary(
                        targetUuid: String,
                        rpcPath: String,
                        headers: Map<String, String>,
                        body: ByteArray,
                        timeoutMs: Int,
                    ): RemoteRelayClient.UnaryResult {
                        return when (rpcPath) {
                            RemoteByokCoordinator.RPC_GET_STANDALONE_DIR -> RemoteRelayClient.UnaryResult.success(
                                JSONObject().put("standaloneDir", winScratchDir).toString().toByteArray(StandardCharsets.UTF_8),
                                emptyMap(),
                            )
                            RemoteDesktopAiConfigClient.RPC_READ_FILE -> RemoteRelayClient.UnaryResult.error(
                                500,
                                2,
                                "{\"code\":\"unknown\",\"message\":\"failed to stat file before reading: Access is denied.\"}",
                            )
                            else -> RemoteRelayClient.UnaryResult.error(404, 5, "unknown")
                        }
                    }
                },
                callback = null,
            )
            try {
                val errRes = JSONObject(errClient.loadDesktopAiConfigSync("desktop-perm-err"))
                assertFalse("Access denied returns retryable ok=false", errRes.getBoolean("ok"))
                assertTrue("Access denied preserves diagnostic error", errRes.optString("error", "").contains("Access is denied"))
                val cachedAfterErr = JSONObject(errClient.getCachedStateJson())
                assertFalse("Access denied must NOT cache unsupported state", cachedAfterErr.getBoolean("loaded"))
            } finally {
                errClient.destroy()
            }

            // 5. Upstream non-Paragrav Desktop (no metadata & no Paragrav home/.gemini layout) -> supported=false
            val upstreamClient = RemoteDesktopAiConfigClient(
                rpcInvoker = object : RemoteDesktopAiConfigClient.RelayRpcInvoker {
                    override fun proxyUnary(
                        targetUuid: String,
                        rpcPath: String,
                        headers: Map<String, String>,
                        body: ByteArray,
                        timeoutMs: Int,
                    ): RemoteRelayClient.UnaryResult {
                        return if (rpcPath == RemoteByokCoordinator.RPC_GET_STANDALONE_DIR) {
                            RemoteRelayClient.UnaryResult.success(
                                JSONObject().put("standaloneDir", "/Users/alice/.gemini/antigravity").toString()
                                    .toByteArray(StandardCharsets.UTF_8),
                                emptyMap(),
                            )
                        } else {
                            RemoteRelayClient.UnaryResult.error(404, 5, "not found")
                        }
                    }
                },
                callback = null,
            )
            try {
                val upRes = JSONObject(upstreamClient.loadDesktopAiConfigSync("pc-upstream"))
                assertTrue("upstream load ok", upRes.getBoolean("ok"))
                assertFalse("upstream supported=false", upRes.getBoolean("supported"))
                assertEq("upstream source", "upstream_desktop", upRes.getString("source"))
                assertFalse("upstream error must not mention Android API Keys sync", upRes.optString("error", "").contains("Android API Keys", ignoreCase = true))
            } finally {
                upstreamClient.destroy()
            }
        }

        private fun testRemoteDesktopLocalAiAndAmbientSync() {
            // 1. RemoteWorkspaceBridge token-gating & zero-overload contract across all 19 @JavascriptInterface methods
            val seenJsMethods = HashSet<String>()
            for (m in RemoteWorkspaceBridge::class.java.methods) {
                if (m.isAnnotationPresent(JavascriptInterface::class.java)) {
                    assertTrue("no overloaded @JavascriptInterface method on RemoteWorkspaceBridge: ${m.name}", seenJsMethods.add(m.name))
                }
            }
            assertEq("RemoteWorkspaceBridge exposes exact 19 @JavascriptInterface methods", 19, seenJsMethods.size)

            val localAiInvokes = AtomicInteger(0)
            val bridge = RemoteWorkspaceBridge(
                byokDelegate = null,
                bridgeToken = "tok-localai-bridge-abcdef",
                desktopAiDelegate = null,
                desktopLocalAiDelegate = object : RemoteWorkspaceBridge.DesktopLocalAiBridgeDelegate {
                    override fun getRemoteDesktopLocalAiStateJson(): String =
                        "{\"ok\":true,\"loaded\":true,\"capable\":true}"

                    override fun invokeRemoteDesktopLocalAiAsync(requestId: String?, requestJson: String?) {
                        localAiInvokes.incrementAndGet()
                    }
                },
            )
            assertTrue("getRemoteDesktopLocalAiState rejects null token", bridge.getRemoteDesktopLocalAiState(null).contains("\"ok\":false"))
            assertTrue("getRemoteDesktopLocalAiState rejects wrong token", bridge.getRemoteDesktopLocalAiState("wrong").contains("\"ok\":false"))
            bridge.invokeRemoteDesktopLocalAiAsync("wrong", "r1", "{\"action\":\"status\"}")
            bridge.invokeRemoteDesktopLocalAiAsync(null, "r2", "{\"action\":\"status\"}")
            assertEq("unauthorized localAi invoke blocked", 0, localAiInvokes.get())

            assertTrue(
                "authorized getRemoteDesktopLocalAiState succeeds",
                bridge.getRemoteDesktopLocalAiState("tok-localai-bridge-abcdef").contains("\"capable\":true"),
            )
            bridge.invokeRemoteDesktopLocalAiAsync("tok-localai-bridge-abcdef", "r3", "{\"action\":\"status\"}")
            assertEq("authorized localAi invoke forwarded", 1, localAiInvokes.get())

            // 2. Metadata validation for Local AI paths & AmbientTheme
            val scratchDir = "C:\\Users\\Alice\\AppData\\Local\\Paragrav\\home\\.gemini\\antigravity-app\\scratch"
            val statePath = "$scratchDir\\paragrav-desktop-localai-state.json"
            val cmdPath = "$scratchDir\\paragrav-desktop-localai-cmd.json"
            val resPath = "$scratchDir\\paragrav-desktop-localai-res.json"
            val byokPath = "C:\\Users\\Alice\\AppData\\Local\\Paragrav\\config\\byok-config.json"

            val validMetaJson = JSONObject()
                .put("format", "paragrav-desktop-remote-v1")
                .put("product", "Paragrav Desktop")
                .put("byokConfigPath", byokPath)
                .put("gatewayPort", 45260)
                .put("platform", "windows")
                .put("localAiCapable", true)
                .put("localAiStatePath", statePath)
                .put("localAiCmdPath", cmdPath)
                .put("localAiResPath", resPath)
                .put(
                    "ambientTheme",
                    JSONObject()
                        .put("enabled", true)
                        .put("color", "#0f8a78")
                        .put("glass", "crystal")
                        .put("glow", "vivid")
                        .put("mode", "light")
                        .put("breathe", true),
                )
                .toString()
            val validDesc = RemoteDesktopAiConfigClient.parseRemoteMetadata("pc-localai", validMetaJson, true)
            assertTrue("valid localAi metadata parsed", validDesc != null && validDesc.localAiCapable)
            assertEq("parsed localAiStatePath", statePath, validDesc!!.localAiStatePath)
            val ambJson = validDesc.ambientThemeJson!!
            assertTrue(
                "parsed normalized ambientTheme with mode & breathe",
                ambJson.contains("#0F8A78") &&
                    ambJson.contains("\"mode\":\"light\"") &&
                    ambJson.contains("\"breathe\":true"),
            )

            // Traversal / UNC / mismatched filename disables localAiCapable fail-closed
            val badPathMeta = JSONObject(validMetaJson)
                .put("localAiCmdPath", "C:\\Users\\Alice\\..\\Windows\\paragrav-desktop-localai-cmd.json")
                .toString()
            val badDesc = RemoteDesktopAiConfigClient.parseRemoteMetadata("pc-localai", badPathMeta, true)
            assertTrue("traversal localAiCmdPath falls back to localAiCapable=false", badDesc != null && !badDesc.localAiCapable)

            val uncMeta = JSONObject(validMetaJson)
                .put("localAiStatePath", "\\\\evil\\share\\paragrav-desktop-localai-state.json")
                .toString()
            val uncDesc = RemoteDesktopAiConfigClient.parseRemoteMetadata("pc-localai", uncMeta, true)
            assertTrue("UNC localAiStatePath falls back to localAiCapable=false", uncDesc != null && !uncDesc.localAiCapable)

            // 3. End-to-end RemoteDesktopLocalAiClient: state load, command/response correlation,
            //    stale requestId skipping, download polling, BYOK sync callback, ambientTheme sync,
            //    unknown action & >64KB rejection, and timeout handling.
            val metaUri = RemoteByokCoordinator.toFileUri("$scratchDir\\paragrav-desktop-remote.json", true)
            val stateUri = RemoteByokCoordinator.toFileUri(statePath, true)
            val cmdUri = RemoteByokCoordinator.toFileUri(cmdPath, true)
            val resUri = RemoteByokCoordinator.toFileUri(resPath, true)

            val dlPercent = AtomicInteger(25)
            val lastWrittenCmd = AtomicReference("")
            val resReadCounter = AtomicInteger(0)
            val remoteAmbientColor = AtomicReference("#0F8A78")
            var forceTimeout = false
            var simulateOlderDesktop = false

            val rpcCalls = AtomicInteger(0)
            val discoveryCalls = AtomicInteger(0)
            val fakeRpc = object : RemoteDesktopAiConfigClient.RelayRpcInvoker {
                override fun proxyUnary(
                    targetUuid: String,
                    rpcPath: String,
                    headers: Map<String, String>,
                    body: ByteArray,
                    timeoutMs: Int,
                ): RemoteRelayClient.UnaryResult {
                    rpcCalls.incrementAndGet()
                    val req = JSONObject(String(body, StandardCharsets.UTF_8))
                    return when (rpcPath) {
                        RemoteByokCoordinator.RPC_GET_STANDALONE_DIR -> {
                            discoveryCalls.incrementAndGet()
                            RemoteRelayClient.UnaryResult.success(
                                JSONObject().put("standaloneDir", scratchDir).toString().toByteArray(StandardCharsets.UTF_8),
                                emptyMap(),
                            )
                        }
                        RemoteDesktopAiConfigClient.RPC_READ_FILE -> {
                            when (req.optString("uri", "")) {
                                metaUri -> {
                                    val metaBody = if (simulateOlderDesktop) {
                                        JSONObject()
                                            .put("format", "paragrav-desktop-remote-v1")
                                            .put("product", "Paragrav Desktop")
                                            .put("byokConfigPath", byokPath)
                                            .put("gatewayPort", 45260)
                                            .put("platform", "windows")
                                            .toString()
                                    } else {
                                        JSONObject(validMetaJson)
                                            .put(
                                                "ambientTheme",
                                                JSONObject()
                                                    .put("enabled", true)
                                                    .put("color", remoteAmbientColor.get())
                                                    .put("glass", "crystal")
                                                    .put("glow", "vivid"),
                                            )
                                            .toString()
                                    }
                                    RemoteRelayClient.UnaryResult.success(
                                        JSONObject().put("content", RelayCodec.base64Encode(metaBody.toByteArray(StandardCharsets.UTF_8)))
                                            .toString().toByteArray(StandardCharsets.UTF_8),
                                        emptyMap(),
                                    )
                                }
                                stateUri -> {
                                    val pct = dlPercent.get()
                                    val stateSnap = JSONObject()
                                        .put("format", "paragrav-desktop-localai-state-v1")
                                        .put("ambientTheme", JSONObject().put("enabled", true).put("color", "#0F8A78").put("glass", "crystal").put("glow", "vivid"))
                                        .put("byokLocalProfileEnabled", true)
                                        .put("byokLocalEnabled", JSONObject().put("qwen3-1.7b", true))
                                        .put(
                                            "state",
                                            JSONObject()
                                                .put("ok", true)
                                                .put("platform", "windows")
                                                .put("runtime", JSONObject().put("installed", true).put("cudaReady", true))
                                                .put(
                                                    "activeDownloads",
                                                    JSONArray().put(
                                                        JSONObject()
                                                            .put("modelId", "qwen3-4b")
                                                            .put("downloadedBytes", pct * 1024 * 1024)
                                                            .put("totalBytes", 100 * 1024 * 1024),
                                                    ),
                                                ),
                                        )
                                        .toString()
                                    RemoteRelayClient.UnaryResult.success(
                                        JSONObject().put("content", RelayCodec.base64Encode(stateSnap.toByteArray(StandardCharsets.UTF_8)))
                                            .toString().toByteArray(StandardCharsets.UTF_8),
                                        emptyMap(),
                                    )
                                }
                                resUri -> {
                                    if (forceTimeout) {
                                        RemoteRelayClient.UnaryResult.success(
                                            JSONObject().put(
                                                "content",
                                                RelayCodec.base64Encode(
                                                    "{\"requestId\":\"stale-old-id\",\"ok\":true}".toByteArray(StandardCharsets.UTF_8),
                                                ),
                                            ).toString().toByteArray(StandardCharsets.UTF_8),
                                            emptyMap(),
                                        )
                                    } else {
                                        // First poll returns stale requestId; second poll returns matching correlated response!
                                        val pollN = resReadCounter.incrementAndGet()
                                        if (pollN == 1) {
                                            RemoteRelayClient.UnaryResult.success(
                                                JSONObject().put(
                                                    "content",
                                                    RelayCodec.base64Encode(
                                                        "{\"requestId\":\"old-req-id\",\"ok\":true}".toByteArray(StandardCharsets.UTF_8),
                                                    ),
                                                ).toString().toByteArray(StandardCharsets.UTF_8),
                                                emptyMap(),
                                            )
                                        } else {
                                            val cmdObj = JSONObject(lastWrittenCmd.get())
                                            val reqId = cmdObj.getString("requestId")
                                            val action = cmdObj.getString("action")
                                            val respObj = JSONObject()
                                                .put("format", "paragrav-desktop-localai-res-v1")
                                                .put("requestId", reqId)
                                                .put("action", action)
                                                .put("ok", true)
                                                .put("byokSynced", action == "toggleModel")
                                                .put("state", JSONObject().put("ok", true).put("platform", "windows"))
                                            if (action == "setAmbientTheme") {
                                                respObj.put("ambientTheme", cmdObj.getJSONObject("params"))
                                            }
                                            RemoteRelayClient.UnaryResult.success(
                                                JSONObject().put("content", RelayCodec.base64Encode(respObj.toString().toByteArray(StandardCharsets.UTF_8)))
                                                    .toString().toByteArray(StandardCharsets.UTF_8),
                                                emptyMap(),
                                            )
                                        }
                                    }
                                }
                                else -> RemoteRelayClient.UnaryResult.error(404, 5, "not found")
                            }
                        }
                        RemoteByokCoordinator.RPC_WRITE_FILE -> {
                            assertEq("WriteFile targets Desktop cmd.json", cmdUri, req.optString("uri", ""))
                            lastWrittenCmd.set(String(RelayCodec.base64Decode(req.optString("content", "")), StandardCharsets.UTF_8))
                            resReadCounter.set(0)
                            RemoteRelayClient.UnaryResult.success("{}".toByteArray(StandardCharsets.UTF_8), emptyMap())
                        }
                        else -> RemoteRelayClient.UnaryResult.error(404, 5, "unknown rpc $rpcPath")
                    }
                }
            }

            val ambientUpdates = ArrayList<String>()
            val byokSyncCount = AtomicInteger(0)
            val aiClient = RemoteDesktopAiConfigClient(
                rpcInvoker = fakeRpc,
                callback = object : RemoteDesktopAiConfigClient.Callback {
                    override fun getConnectedDesktopUuid(): String = "pc-localai"
                    override fun onDesktopAiConfigChanged(snapshotJson: String, triggerUserStatusRefresh: Boolean) {}
                    override fun onDesktopAiConfigResult(requestId: String, resultJson: String, triggerUserStatusRefresh: Boolean) {}
                    override fun onDesktopAiProfileTestResult(requestId: String, resultJson: String) {}
                    override fun onDesktopAmbientThemeDiscovered(ambientThemeJson: String) {
                        ambientUpdates.add(ambientThemeJson)
                    }
                },
            )
            val localAiClient = RemoteDesktopLocalAiClient(
                rpcInvoker = fakeRpc,
                aiConfigClient = aiClient,
                callback = object : RemoteDesktopLocalAiClient.Callback {
                    override fun getConnectedDesktopUuid(): String = "pc-localai"
                    override fun onDesktopLocalAiStateChanged(stateJson: String) {}
                    override fun onDesktopLocalAiResult(requestId: String, resultJson: String) {}
                    override fun onDesktopAmbientThemeSynced(ambientThemeJson: String) {
                        ambientUpdates.add(ambientThemeJson)
                    }
                    override fun onDesktopLocalAiByokSynced() {
                        byokSyncCount.incrementAndGet()
                    }
                },
                initialPollDelayMs = 1L,
                pollIntervalMs = 5L,
                commandTimeoutMs = 120L,
                queryTimeoutMs = 120L,
            )

            try {
                // Client-side allowlist & size cap reject BEFORE any relay RPC call
                val callsBeforeBad = rpcCalls.get()
                val badAct = JSONObject(localAiClient.invokeCommandSync("pc-localai", "{\"action\":\"execShell\",\"params\":{}}"))
                assertFalse("unknown action rejected client-side", badAct.getBoolean("ok"))
                assertEq("zero RPC calls made for disallowed action", callsBeforeBad, rpcCalls.get())

                val hugeJson = "{\"action\":\"status\",\"params\":{\"pad\":\"" + "x".repeat(70_000) + "\"}}"
                val hugeRes = JSONObject(localAiClient.invokeCommandSync("pc-localai", hugeJson))
                assertFalse("oversized request (>64KB) rejected client-side", hugeRes.getBoolean("ok"))
                assertEq("zero RPC calls made for oversized payload", callsBeforeBad, rpcCalls.get())

                // State load + live download polling (verifies ensureDescriptorSync caches descriptor without rediscovery)
                val st1 = JSONObject(localAiClient.loadStateSync("pc-localai"))
                assertTrue("loadStateSync ok & capable", st1.getBoolean("ok") && st1.getBoolean("capable"))
                assertEq("initial discovery ran exactly once", 1, discoveryCalls.get())
                assertTrue("descriptor cached after ensureDescriptorSync", aiClient.getCachedDescriptor("pc-localai") != null)
                assertEq(
                    "download poll 1 sees 25MB",
                    25 * 1024 * 1024,
                    st1.getJSONObject("state").getJSONArray("activeDownloads").getJSONObject(0).getInt("downloadedBytes"),
                )
                dlPercent.set(80)
                val st2 = JSONObject(localAiClient.invokeCommandSync("pc-localai", "{\"action\":\"loadState\"}"))
                assertEq("subsequent loadState reuses cached descriptor (0 rediscovery RPCs)", 1, discoveryCalls.get())
                assertEq(
                    "download poll 2 sees 80MB",
                    80 * 1024 * 1024,
                    st2.getJSONObject("state").getJSONArray("activeDownloads").getJSONObject(0).getInt("downloadedBytes"),
                )

                // forceRediscover=true refreshes the cached descriptor for subsequent calls
                remoteAmbientColor.set("#E11D48")
                val refreshedDesc = aiClient.ensureDescriptorSync("pc-localai", forceRediscover = true)
                assertEq("forceRediscover ran discovery once more", 2, discoveryCalls.get())
                assertTrue(
                    "forceRediscover updated cached descriptor ambientTheme",
                    refreshedDesc?.ambientThemeJson?.contains("#E11D48") == true &&
                        aiClient.getCachedDescriptor("pc-localai")?.ambientThemeJson?.contains("#E11D48") == true,
                )
                assertTrue(
                    "cached descriptor reused after forceRediscover",
                    aiClient.ensureDescriptorSync("pc-localai", forceRediscover = false)
                        ?.ambientThemeJson?.contains("#E11D48") == true,
                )
                assertEq("no extra discovery after forceRediscover refresh", 2, discoveryCalls.get())

                // Correlated toggleModel skips stale requestId on poll 1, succeeds on poll 2, triggers BYOK sync
                val tog = JSONObject(
                    localAiClient.invokeCommandSync(
                        "pc-localai",
                        "{\"action\":\"toggleModel\",\"params\":{\"modelId\":\"qwen3-1.7b\",\"enabled\":true}}",
                    ),
                )
                assertTrue("toggleModel ok & byokSynced", tog.getBoolean("ok") && tog.getBoolean("byokSynced"))
                assertEq("onDesktopLocalAiByokSynced called once", 1, byokSyncCount.get())

                // setAmbientTheme persists & fires onDesktopAmbientThemeSynced with normalized color, mode & breathe
                ambientUpdates.clear()
                val amb = JSONObject(
                    localAiClient.invokeCommandSync(
                        "pc-localai",
                        "{\"action\":\"setAmbientTheme\",\"params\":{\"enabled\":true,\"color\":\"#8b5cf6\",\"glass\":\"balanced\",\"glow\":\"rich\",\"mode\":\"light\",\"breathe\":true}}",
                    ),
                )
                assertTrue("setAmbientTheme ok", amb.getBoolean("ok"))
                assertTrue(
                    "ambientTheme callback received normalized color, mode=light & breathe=true",
                    ambientUpdates.any {
                        it.contains("#8B5CF6") &&
                            it.contains("\"mode\":\"light\"") &&
                            it.contains("\"breathe\":true")
                    },
                )

                // Timeout handling when Desktop doesn't reply with matching requestId
                forceTimeout = true
                val toRes = JSONObject(localAiClient.invokeCommandSync("pc-localai", "{\"action\":\"status\",\"params\":{}}"))
                assertFalse("timeout returns ok=false", toRes.getBoolean("ok"))
                assertTrue("timeout flags timedOut=true", toRes.optBoolean("timedOut", false))

                // Older Desktop without localAiCapable gracefully returns capable=false
                forceTimeout = false
                simulateOlderDesktop = true
                aiClient.clearSession()
                assertTrue("clearSession clears cached descriptor", aiClient.getCachedDescriptor("pc-localai") == null)
                localAiClient.clearSession()
                val oldRes = JSONObject(localAiClient.loadStateSync("pc-old", forceRediscover = true))
                assertTrue("older Desktop load ok", oldRes.getBoolean("ok"))
                assertFalse("older Desktop capable=false", oldRes.getBoolean("capable"))
            } finally {
                localAiClient.destroy()
                aiClient.destroy()
            }

            // 4. RemoteRelayServer authoritative Desktop ambientTheme survives Android theme updates & resets on target switch
            val relaySrv = RemoteRelayServer(null, null, 0)
            relaySrv.setActiveTarget("pc-1", "PC 1", "sess-1", "tok-1", null)
            relaySrv.setDesktopAmbientThemeJson("{\"enabled\":true,\"color\":\"#0f8a78\",\"glass\":\"crystal\",\"glow\":\"vivid\",\"mode\":\"light\",\"breathe\":true}")
            assertTrue(
                "Desktop ambient theme overrides fallback with mode & breathe",
                relaySrv.getEffectiveAmbientThemeJson().contains("#0F8A78") &&
                    relaySrv.getEffectiveAmbientThemeJson().contains("\"mode\":\"light\"") &&
                    relaySrv.getEffectiveAmbientThemeJson().contains("\"breathe\":true"),
            )
            // Legacy Desktop JSON without mode/breathe defaults cleanly to mode="dark", breathe=false
            relaySrv.setDesktopAmbientThemeJson("{\"enabled\":true,\"color\":\"#0f8a78\",\"glass\":\"crystal\",\"glow\":\"vivid\"}")
            assertTrue(
                "Legacy Desktop ambient JSON defaults mode=dark & breathe=false",
                relaySrv.getEffectiveAmbientThemeJson().contains("\"mode\":\"dark\"") &&
                    relaySrv.getEffectiveAmbientThemeJson().contains("\"breathe\":false"),
            )
            // Re-calling setActiveTarget for SAME PC preserves Desktop ambient theme
            relaySrv.setActiveTarget("pc-1", "PC 1", "sess-2", "tok-1", null)
            assertTrue("Same PC preserves Desktop ambient theme", relaySrv.getEffectiveAmbientThemeJson().contains("#0F8A78"))
            // Switching to DIFFERENT PC resets Desktop ambient theme cleanly
            relaySrv.setActiveTarget("pc-2", "PC 2", "sess-3", "tok-1", null)
            assertFalse("Different PC clears previous Desktop ambient theme", relaySrv.getEffectiveAmbientThemeJson().contains("#0F8A78"))
        }
    }
}

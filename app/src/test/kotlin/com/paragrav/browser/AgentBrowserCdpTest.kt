package com.paragrav.browser

import com.paragrav.remote.RelayCodec
import com.paragrav.remote.RelayWebSocket
import com.paragrav.util.IoUtil
import org.junit.Test
import java.io.ByteArrayOutputStream
import java.io.File
import java.io.FileOutputStream
import java.io.IOException
import java.io.InputStream
import java.io.OutputStream
import java.net.InetAddress
import java.net.ServerSocket
import java.net.Socket
import java.nio.charset.StandardCharsets
import java.nio.file.Files
import java.util.concurrent.ExecutorService
import java.util.concurrent.Executors
import java.util.concurrent.atomic.AtomicInteger
import java.util.concurrent.atomic.AtomicReference

/**
 * Pure-JVM unit & loopback socket test suite for [CdpConfigSeeder],
 * [CdpJsonUtil], [CdpWsInterceptor], [CdpLoopbackProxyCore], and [AgentBrowserTabManager].
 * Supports both JUnit 4 (`@Test`) and standalone JVM `main(args)`.
 */
class AgentBrowserCdpTest {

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
            testConfigSeeder()
            testCdpJsonUtil()
            testUrlSchemeAndHostSecurityPolicies()
            testV242PasswordManagersPasteAndUploadGuards()
            testCdpWsInterceptor()
            testCdpLoopbackProxyCoreBuiltinAndExternal()
            testTabManagerSingletonRecreatesAfterDestroyAll()
            println("AgentBrowserCdpTest: ALL $passed ASSERTIONS PASSED")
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

        private fun assertContains(label: String, needle: String, haystack: String?) {
            if (haystack == null || !haystack.contains(needle)) {
                throw AssertionError("$label: expected to contain <$needle> in <$haystack>")
            }
            passed++
        }

        @Throws(Exception::class)
        private fun testConfigSeeder() {
            val root = createTempDir("agy-cdp-seeder-")
            val filesDir = File(root, "files")
            val cacheDir = File(root, "cache")
            filesDir.mkdirs()
            cacheDir.mkdirs()

            try {
                CdpConfigSeeder.writeDevToolsActivePort(filesDir, 45270)
                val portA = readUtf8(File(CdpConfigSeeder.getBrowserUserDataDir(filesDir), "DevToolsActivePort"))
                val portB = readUtf8(File(CdpConfigSeeder.getChromeUserDataDir(filesDir), "DevToolsActivePort"))
                assertEq("agy-browser DevToolsActivePort", "45270\n/devtools/browser\n", portA)
                assertEq("google-chrome DevToolsActivePort", "45270\n/devtools/browser\n", portB)

                CdpConfigSeeder.ensureCd4aConfig(filesDir, cacheDir)
                val cfgFile = CdpConfigSeeder.getCd4aConfigFile(filesDir)
                val cfgText = readUtf8(cfgFile)
                val expectedUserDataDir = CdpConfigSeeder.getBrowserUserDataDir(filesDir).absolutePath
                assertEq("cd4a userDataDir", expectedUserDataDir, CdpJsonUtil.extractStringField(cfgText, "userDataDir"))
                assertContains("cd4a filesystemRoot filesDir", CdpJsonUtil.escapeString(filesDir.absolutePath), cfgText)
                assertContains("cd4a filesystemRoot cacheDir", CdpJsonUtil.escapeString(cacheDir.absolutePath), cfgText)
                assertContains("cd4a filesystemRoot sdcard", "/storage/emulated/0", cfgText)

                // Merge into partial user config
                writeUtf8(cfgFile, "{\"headless\": true}")
                CdpConfigSeeder.ensureCd4aConfig(filesDir, cacheDir)
                val merged = readUtf8(cfgFile)
                assertTrue("merged keeps headless", CdpJsonUtil.hasTopLevelKey(merged, "headless"))
                assertEq("merged adds userDataDir", expectedUserDataDir, CdpJsonUtil.extractStringField(merged, "userDataDir"))
                assertTrue("merged adds filesystemRoot", CdpJsonUtil.hasTopLevelKey(merged, "filesystemRoot"))

                // Preserve explicit user browserUrl override
                val explicit = "{\"browserUrl\": \"http://127.0.0.1:9333\"}"
                writeUtf8(cfgFile, explicit)
                CdpConfigSeeder.ensureCd4aConfig(filesDir, cacheDir)
                assertEq("preserves browserUrl override", explicit, readUtf8(cfgFile))

                // Preserve custom userDataDir override
                val customDir = "{\"userDataDir\": \"/data/local/tmp/my-chrome\"}"
                writeUtf8(cfgFile, customDir)
                CdpConfigSeeder.ensureCd4aConfig(filesDir, cacheDir)
                assertEq("preserves custom userDataDir", customDir, readUtf8(cfgFile))

                // External CDP port reading
                assertEq("default external port", 9222, CdpConfigSeeder.readExternalCdpPort(filesDir, 9222))
                val extPortFile = File(CdpConfigSeeder.getBrowserUserDataDir(filesDir), "external_cdp_port")
                writeUtf8(extPortFile, " 9333 \n")
                assertEq("configured external port", 9333, CdpConfigSeeder.readExternalCdpPort(filesDir, 9222))
                writeUtf8(extPortFile, "not-a-port")
                assertEq("invalid external port fallback", 9222, CdpConfigSeeder.readExternalCdpPort(filesDir, 9222))

                CdpConfigSeeder.removeDevToolsActivePort(filesDir)
                assertFalse(
                    "removed agy-browser DevToolsActivePort",
                    File(CdpConfigSeeder.getBrowserUserDataDir(filesDir), "DevToolsActivePort").exists(),
                )
                assertFalse(
                    "removed google-chrome DevToolsActivePort",
                    File(CdpConfigSeeder.getChromeUserDataDir(filesDir), "DevToolsActivePort").exists(),
                )
            } finally {
                deleteRecursive(root)
            }
        }

        private fun testCdpJsonUtil() {
            val msg = "{\"id\":42,\"method\":\"Target.createTarget\",\"sessionId\":\"s-1\",\"params\":{\"url\":\"https://example.com/a?x=1&y=2\",\"bounds\":{\"width\":900,\"height\":600}}}"
            assertEq("id", 42, CdpJsonUtil.extractIntField(msg, "id"))
            assertEq("method", "Target.createTarget", CdpJsonUtil.extractStringField(msg, "method"))
            assertEq("sessionId", "s-1", CdpJsonUtil.extractStringField(msg, "sessionId"))
            val params = CdpJsonUtil.extractRawField(msg, "params")
            assertEq("params.url", "https://example.com/a?x=1&y=2", CdpJsonUtil.extractStringField(params, "url"))
            val bounds = CdpJsonUtil.extractRawField(params, "bounds")
            assertEq("bounds.width", 900, CdpJsonUtil.extractIntField(bounds, "width"))
            assertEq("bounds.height", 600, CdpJsonUtil.extractIntField(bounds, "height"))

            val version = "{\"Browser\":\"Chrome/149.0\",\"webSocketDebuggerUrl\":\"ws://localhost/devtools/browser/uuid-1\"}"
            assertEq("ws path", "/devtools/browser/uuid-1", CdpJsonUtil.extractWsPathFromVersionJson(version))
            val rewritten = CdpJsonUtil.rewriteWebSocketHost(version, "127.0.0.1:45270")
            assertContains("rewritten version ws", "ws://127.0.0.1:45270/devtools/browser/uuid-1", rewritten)

            val listJson = "[{\"id\":\"T1\",\"webSocketDebuggerUrl\":\"ws://127.0.0.1:9222/devtools/page/T1\"}]"
            assertContains(
                "rewritten list ws",
                "ws://127.0.0.1:45270/devtools/page/T1",
                CdpJsonUtil.rewriteWebSocketHost(listJson, "127.0.0.1:45270"),
            )

            val arr = "[{\"targetId\":\"P1\",\"type\":\"webview\"},{\"targetId\":\"P2\",\"type\":\"page\"}]"
            val objs = CdpJsonUtil.splitTopLevelArrayObjects(arr)
            assertEq("split array count", 2, objs.size)
            assertEq("split obj 0 id", "P1", CdpJsonUtil.extractStringField(objs[0], "targetId"))
            assertEq(
                "normalize webview type",
                "page",
                CdpJsonUtil.extractStringField(CdpJsonUtil.normalizeWebViewTypeInJson(objs[0]), "type"),
            )
        }

        @Throws(IOException::class)
        private fun readReplyForId(inStream: InputStream, expectedId: Int, eventsOut: MutableList<String>?): String {
            while (true) {
                val f = RelayWebSocket.readFrame(inStream)
                    ?: throw IOException("EOF waiting for id=$expectedId")
                if (f.opcode != RelayWebSocket.OP_TEXT) {
                    continue
                }
                val text = f.text()
                val id = CdpJsonUtil.extractIntField(text, "id")
                if (id != null && id == expectedId) {
                    return text
                }
                eventsOut?.add(text)
            }
        }

        @Throws(Exception::class)
        private fun testCdpWsInterceptor() {
            val exec = Executors.newCachedThreadPool()
            val upstreamReceived = ArrayList<String>()
            val createdUrls = ArrayList<String>()
            val activatedIds = ArrayList<String>()
            val closedIds = ArrayList<String>()
            val vpWidth = AtomicInteger(1280)
            val vpHeight = AtomicInteger(720)

            val upstreamServer = ServerSocket(0, 10, InetAddress.getByName("127.0.0.1"))
            val bridgeServer = ServerSocket(0, 10, InetAddress.getByName("127.0.0.1"))

            val upstreamTask = exec.submit {
                try {
                    upstreamServer.accept().use { s ->
                        val input = s.getInputStream()
                        val out = s.getOutputStream()
                        val h = readHttpRequestHeaders(input)
                        RelayWebSocket.performServerHandshake(out, h)
                        while (true) {
                            val f = RelayWebSocket.readFrame(input)
                            if (f == null || f.opcode == RelayWebSocket.OP_CLOSE) {
                                break
                            }
                            if (f.opcode == RelayWebSocket.OP_TEXT) {
                                val text = f.text()
                                upstreamReceived.add(text)
                                val id = CdpJsonUtil.extractIntField(text, "id")
                                val method = CdpJsonUtil.extractStringField(text, "method")
                                val sessionId = CdpJsonUtil.extractStringField(text, "sessionId")
                                when (method) {
                                    "Target.getBrowserContexts" -> RelayWebSocket.writeTextFrame(
                                        out,
                                        "{\"id\":$id,\"error\":{\"code\":-32601,\"message\":\"unsupported\"}}",
                                    )
                                    "Target.setDiscoverTargets" -> RelayWebSocket.writeTextFrame(
                                        out,
                                        "{\"id\":$id,\"result\":{}}",
                                    )
                                    "Target.getTargets" -> RelayWebSocket.writeTextFrame(
                                        out,
                                        "{\"id\":$id,\"result\":{\"targetInfos\":[{\"targetId\":\"wv-0\",\"type\":\"webview\",\"title\":\"Init\",\"url\":\"about:blank\",\"attached\":false,\"canAccessOpener\":false}]}}",
                                    )
                                    "Target.attachToTarget" -> {
                                        val params = CdpJsonUtil.extractRawField(text, "params")
                                        val tid = params?.let { CdpJsonUtil.extractStringField(it, "targetId") } ?: "wv-0"
                                        RelayWebSocket.writeTextFrame(
                                            out,
                                            "{\"id\":$id,\"result\":{\"sessionId\":\"real-sess-$tid\"}}",
                                        )
                                    }
                                    "Page.navigate" -> RelayWebSocket.writeTextFrame(
                                        out,
                                        "{\"id\":$id,\"sessionId\":${CdpJsonUtil.escapeString(sessionId)},\"result\":{\"frameId\":\"F1\"}}",
                                    )
                                }
                            }
                        }
                    }
                } catch (_: IOException) {
                }
            }

            val bridgeTask = exec.submit {
                try {
                    bridgeServer.accept().use { client ->
                        Socket(InetAddress.getByName("127.0.0.1"), upstreamServer.localPort).use { upstream ->
                            val cIn = client.getInputStream()
                            val cOut = client.getOutputStream()
                            val cHeaders = readHttpRequestHeaders(cIn)
                            RelayWebSocket.performServerHandshake(cOut, cHeaders)

                            val uOut = upstream.getOutputStream()
                            val uIn = upstream.getInputStream()
                            performClientWsHandshake(
                                uOut, uIn, "/devtools/browser", "127.0.0.1:${upstreamServer.localPort}",
                            )

                            val tabs = object : CdpWsInterceptor.TabActions {
                                override fun createTarget(url: String): String {
                                    createdUrls.add(url)
                                    return "tab-${createdUrls.size}"
                                }

                                override fun closeTarget(targetId: String): Boolean {
                                    closedIds.add(targetId)
                                    return "tab-1" == targetId
                                }

                                override fun activateTarget(targetId: String) {
                                    activatedIds.add(targetId)
                                }

                                override fun getViewportSize(): IntArray = intArrayOf(vpWidth.get(), vpHeight.get())

                                override fun resizeViewport(width: Int, height: Int) {
                                    vpWidth.set(width)
                                    vpHeight.set(height)
                                }
                            }
                            CdpWsInterceptor.bridgeBrowserWebSocket(cIn, cOut, uIn, uOut, tabs, exec)
                        }
                    }
                } catch (_: IOException) {
                }
            }

            try {
                Socket(InetAddress.getByName("127.0.0.1"), bridgeServer.localPort).use { client ->
                    client.soTimeout = 3000
                    val cOut = client.getOutputStream()
                    val cIn = client.getInputStream()
                    performClientWsHandshake(
                        cOut, cIn, "/devtools/browser", "127.0.0.1:${bridgeServer.localPort}",
                    )

                    val events = ArrayList<String>()

                    // 0. Virtual Tab-Target hierarchy synthesis (discover + setAutoAttach -> tab -> nested setAutoAttach -> page)
                    RelayWebSocket.writeMaskedTextFrame(
                        cOut,
                        "{\"id\":100,\"method\":\"Target.setDiscoverTargets\",\"params\":{\"discover\":true}}",
                    )
                    val rDiscover = readReplyForId(cIn, 100, events)
                    assertEq("setDiscoverTargets id", 100, CdpJsonUtil.extractIntField(rDiscover, "id"))
                    assertTrue(
                        "webview normalized to page on targetCreated",
                        events.any { ev ->
                            ev.contains("Target.targetCreated") && ev.contains("\"type\":\"page\"") && ev.contains("wv-0")
                        },
                    )

                    events.clear()
                    RelayWebSocket.writeMaskedTextFrame(
                        cOut,
                        "{\"id\":101,\"method\":\"Target.setAutoAttach\",\"params\":{\"autoAttach\":true,\"waitForDebuggerOnStart\":true,\"flatten\":true,\"filter\":[{\"type\":\"page\",\"exclude\":true}]}}",
                    )
                    val rAutoAttach = readReplyForId(cIn, 101, events)
                    assertEq("setAutoAttach id", 101, CdpJsonUtil.extractIntField(rAutoAttach, "id"))
                    val tabAttachEv = events.firstOrNull { ev ->
                        ev.contains("Target.attachedToTarget") && ev.contains("tab_sess_wv-0")
                    } ?: ""
                    assertContains("virtual tab attached event", "\"type\":\"tab\"", tabAttachEv)

                    events.clear()
                    RelayWebSocket.writeMaskedTextFrame(
                        cOut,
                        "{\"id\":102,\"sessionId\":\"tab_sess_wv-0\",\"method\":\"Target.setAutoAttach\",\"params\":{\"autoAttach\":true,\"waitForDebuggerOnStart\":true,\"flatten\":true}}",
                    )
                    val rTabAutoAttach = readReplyForId(cIn, 102, events)
                    assertEq("tab setAutoAttach sessionId", "tab_sess_wv-0", CdpJsonUtil.extractStringField(rTabAutoAttach, "sessionId"))
                    val pageAttachEv = events.firstOrNull { ev ->
                        ev.contains("Target.attachedToTarget") && ev.contains("real-sess-wv-0")
                    } ?: ""
                    assertEq(
                        "child page attach has parent tab sessionId",
                        "tab_sess_wv-0",
                        CdpJsonUtil.extractStringField(pageAttachEv, "sessionId"),
                    )

                    RelayWebSocket.writeMaskedTextFrame(
                        cOut,
                        "{\"id\":103,\"sessionId\":\"tab_sess_wv-0\",\"method\":\"Target.getTargetInfo\"}",
                    )
                    val rTabInfo = readReplyForId(cIn, 103, events)
                    assertContains("tab getTargetInfo returns tabId", "\"targetId\":\"tab_wv-0\"", rTabInfo)

                    // 1. Target.createTarget
                    events.clear()
                    RelayWebSocket.writeMaskedTextFrame(
                        cOut,
                        "{\"id\":1,\"method\":\"Target.createTarget\",\"params\":{\"url\":\"https://example.com\"}}",
                    )
                    val r1 = readReplyForId(cIn, 1, events)
                    assertEq("createTarget id", 1, CdpJsonUtil.extractIntField(r1, "id"))
                    assertEq(
                        "createTarget result",
                        "tab-1",
                        CdpJsonUtil.extractStringField(CdpJsonUtil.extractRawField(r1, "result"), "targetId"),
                    )
                    assertEq("createTarget url recorded", "https://example.com", createdUrls[0])
                    assertTrue(
                        "createTarget emits virtual tab attach",
                        events.any { ev -> ev.contains("Target.attachedToTarget") && ev.contains("tab_sess_tab-1") },
                    )

                    // 2. Target.activateTarget
                    RelayWebSocket.writeMaskedTextFrame(
                        cOut,
                        "{\"id\":2,\"method\":\"Target.activateTarget\",\"params\":{\"targetId\":\"tab-1\"}}",
                    )
                    val r2 = readReplyForId(cIn, 2, events)
                    assertEq("activateTarget id", 2, CdpJsonUtil.extractIntField(r2, "id"))
                    assertEq("activateTarget recorded", "tab-1", activatedIds[0])

                    // 3. Browser.getWindowForTarget with sessionId
                    RelayWebSocket.writeMaskedTextFrame(
                        cOut,
                        "{\"id\":3,\"sessionId\":\"sess-99\",\"method\":\"Browser.getWindowForTarget\"}",
                    )
                    val r3 = readReplyForId(cIn, 3, events)
                    assertEq("getWindowForTarget sessionId", "sess-99", CdpJsonUtil.extractStringField(r3, "sessionId"))
                    assertContains("getWindowForTarget 1280", "\"width\":1280", r3)

                    // 4. Browser.setWindowBounds + Browser.getWindowBounds
                    RelayWebSocket.writeMaskedTextFrame(
                        cOut,
                        "{\"id\":4,\"sessionId\":\"sess-99\",\"method\":\"Browser.setWindowBounds\",\"params\":{\"windowId\":1,\"bounds\":{\"width\":800,\"height\":600}}}",
                    )
                    val r4 = readReplyForId(cIn, 4, events)
                    assertEq("setWindowBounds id", 4, CdpJsonUtil.extractIntField(r4, "id"))
                    assertEq("resized width", 800, vpWidth.get())
                    assertEq("resized height", 600, vpHeight.get())

                    RelayWebSocket.writeMaskedTextFrame(
                        cOut,
                        "{\"id\":5,\"method\":\"Browser.getWindowBounds\",\"params\":{\"windowId\":1}}",
                    )
                    val r5 = readReplyForId(cIn, 5, events)
                    assertContains("getWindowBounds 800", "\"width\":800", r5)

                    // 5. Target.closeTarget
                    events.clear()
                    RelayWebSocket.writeMaskedTextFrame(
                        cOut,
                        "{\"id\":6,\"method\":\"Target.closeTarget\",\"params\":{\"targetId\":\"tab-1\"}}",
                    )
                    val r6 = readReplyForId(cIn, 6, events)
                    assertContains("closeTarget success true", "\"success\":true", r6)
                    assertEq("closeTarget recorded", "tab-1", closedIds[0])
                    assertTrue(
                        "closeTarget emits detachedFromTarget",
                        events.any { ev -> ev.contains("Target.detachedFromTarget") && ev.contains("tab_sess_tab-1") },
                    )

                    // 6. Target.getBrowserContexts error fallback
                    RelayWebSocket.writeMaskedTextFrame(cOut, "{\"id\":7,\"method\":\"Target.getBrowserContexts\"}")
                    val r7 = readReplyForId(cIn, 7, events)
                    assertEq("getBrowserContexts fallback", "{\"id\":7,\"result\":{\"browserContextIds\":[]}}", r7)

                    // 7. Pass-through Page.navigate for allowed https:// URL
                    RelayWebSocket.writeMaskedTextFrame(
                        cOut,
                        "{\"id\":8,\"sessionId\":\"sess-99\",\"method\":\"Page.navigate\",\"params\":{\"url\":\"https://example.org\"}}",
                    )
                    val r8 = readReplyForId(cIn, 8, events)
                    assertContains("passthrough Page.navigate frameId", "\"frameId\":\"F1\"", r8)
                    assertEq("passthrough sessionId", "sess-99", CdpJsonUtil.extractStringField(r8, "sessionId"))

                    // 7b. Blocked disallowed schemes in Target.createTarget and Page.navigate
                    val createdBefore = createdUrls.size
                    RelayWebSocket.writeMaskedTextFrame(
                        cOut,
                        "{\"id\":81,\"method\":\"Target.createTarget\",\"params\":{\"url\":\"file:///etc/passwd\"}}",
                    )
                    val r81 = readReplyForId(cIn, 81, events)
                    assertContains("createTarget file:// blocked", "\"error\"", r81)
                    assertEq("createTarget file:// never invoked tab creation", createdBefore, createdUrls.size)

                    RelayWebSocket.writeMaskedTextFrame(
                        cOut,
                        "{\"id\":82,\"sessionId\":\"sess-99\",\"method\":\"Page.navigate\",\"params\":{\"url\":\"file:///data/user/0/com.paragrav/files/logs/gateway.token\"}}",
                    )
                    val r82 = readReplyForId(cIn, 82, events)
                    assertContains("Page.navigate file:// blocked", "\"error\"", r82)

                    RelayWebSocket.writeMaskedTextFrame(
                        cOut,
                        "{\"id\":83,\"sessionId\":\"sess-99\",\"method\":\"Page.navigate\",\"params\":{\"url\":\"javascript:alert(1)\"}}",
                    )
                    val r83 = readReplyForId(cIn, 83, events)
                    assertContains("Page.navigate javascript: blocked", "\"error\"", r83)

                    RelayWebSocket.writeMaskedTextFrame(
                        cOut,
                        "{\"id\":84,\"sessionId\":\"sess-99\",\"method\":\"Page.navigate\",\"params\":{\"url\":\"content://com.paragrav.fileprovider/secret\"}}",
                    )
                    val r84 = readReplyForId(cIn, 84, events)
                    assertContains("Page.navigate content:// blocked", "\"error\"", r84)

                    // 7c. v2.42.0 browser safety: password manager vault blocking, paste shortcut drop, sensitive upload block
                    val createdBeforeVault = createdUrls.size
                    RelayWebSocket.writeMaskedTextFrame(
                        cOut,
                        "{\"id\":85,\"method\":\"Target.createTarget\",\"params\":{\"url\":\"https://vault.bitwarden.com/#/login\"}}",
                    )
                    val r85 = readReplyForId(cIn, 85, events)
                    assertContains("createTarget password manager blocked", "password manager", r85)
                    assertEq("createTarget password manager never opened tab", createdBeforeVault, createdUrls.size)

                    RelayWebSocket.writeMaskedTextFrame(
                        cOut,
                        "{\"id\":86,\"sessionId\":\"sess-99\",\"method\":\"Page.navigate\",\"params\":{\"url\":\"https://passwords.google.com/options\"}}",
                    )
                    val r86 = readReplyForId(cIn, 86, events)
                    assertContains("Page.navigate passwords.google.com blocked", "password manager", r86)

                    val upstreamBeforePaste = upstreamReceived.size
                    RelayWebSocket.writeMaskedTextFrame(
                        cOut,
                        "{\"id\":87,\"sessionId\":\"sess-99\",\"method\":\"Input.dispatchKeyEvent\",\"params\":{\"type\":\"keyDown\",\"key\":\"v\",\"code\":\"KeyV\",\"modifiers\":2,\"windowsVirtualKeyCode\":86}}",
                    )
                    val r87 = readReplyForId(cIn, 87, events)
                    assertEq("Ctrl+V dropped with empty result", "{\"id\":87,\"sessionId\":\"sess-99\",\"result\":{}}", r87)
                    assertEq("Ctrl+V never forwarded upstream", upstreamBeforePaste, upstreamReceived.size)

                    RelayWebSocket.writeMaskedTextFrame(
                        cOut,
                        "{\"id\":88,\"sessionId\":\"sess-99\",\"method\":\"DOM.setFileInputFiles\",\"params\":{\"nodeId\":1,\"files\":[\"/data/user/0/com.paragrav/files/.gemini/jetski-standalone-oauth-token\"]}}",
                    )
                    val r88 = readReplyForId(cIn, 88, events)
                    assertContains("DOM.setFileInputFiles OAuth token blocked", "restricted path", r88)

                    // 7b. C2: Duplicate JSON key smuggling rejected fail-closed
                    RelayWebSocket.writeMaskedTextFrame(
                        cOut,
                        "{\"id\":89,\"method\":\"Page.enable\",\"method\":\"Runtime.evaluate\",\"params\":{\"expression\":\"1+1\"}}",
                    )
                    val r89 = readReplyForId(cIn, 89, events)
                    assertContains("duplicate key smuggling blocked", "Duplicate", r89)
                    assertTrue(
                        "upstream never received duplicate-key smuggled Runtime.evaluate",
                        upstreamReceived.none { m -> m.contains("\"id\":89") },
                    )

                    // 8. Browser.close
                    RelayWebSocket.writeMaskedTextFrame(cOut, "{\"id\":9,\"method\":\"Browser.close\"}")
                    val r9 = readReplyForId(cIn, 9, events)
                    assertEq("Browser.close reply", "{\"id\":9,\"result\":{}}", r9)

                    // 9. Ping/Pong
                    RelayWebSocket.writeMaskedFrame(cOut, RelayWebSocket.OP_PING, "hi".toByteArray(StandardCharsets.UTF_8))
                    val pong = RelayWebSocket.readFrame(cIn)!!
                    assertEq("pong opcode", RelayWebSocket.OP_PONG, pong.opcode)
                    assertEq("pong payload", "hi", pong.text())

                    RelayWebSocket.writeMaskedFrame(cOut, RelayWebSocket.OP_CLOSE, ByteArray(0))
                    assertTrue(
                        "upstream never received raw browser setAutoAttach exclude:page",
                        upstreamReceived.none { m -> m.contains("\"exclude\":true") },
                    )
                }
            } finally {
                IoUtil.closeQuietly(upstreamServer)
                IoUtil.closeQuietly(bridgeServer)
                upstreamTask.cancel(true)
                bridgeTask.cancel(true)
                exec.shutdownNow()
            }
        }

        @Throws(Exception::class)
        private fun testCdpLoopbackProxyCoreBuiltinAndExternal() {
            val root = createTempDir("agy-cdp-router-")
            val filesDir = File(root, "files")
            val cacheDir = File(root, "cache")
            filesDir.mkdirs()
            cacheDir.mkdirs()

            val exec = Executors.newCachedThreadPool()
            val externalSawWsPath = AtomicReference<String?>()

            // Allocate a closed port for initial external_cdp_port so built-in backend wins first.
            val closedPort = ServerSocket(0, 1, InetAddress.getByName("127.0.0.1")).use { it.localPort }
            val extPortFile = File(CdpConfigSeeder.getBrowserUserDataDir(filesDir), "external_cdp_port")
            writeUtf8(extPortFile, "$closedPort\n")

            val builtinServer = startMockCdpServer(exec, "/devtools/browser", null)
            var externalServer: ServerSocket? = null
            val router = CdpLoopbackProxyCore(
                filesDir, cacheDir, 0,
                CdpLoopbackProxyCore.BackendResolver { builtinServer.localPort },
            )

            try {
                val routerPort = router.start()
                assertTrue("router bound ephemeral port", routerPort > 0)
                val activePortTxt = readUtf8(File(CdpConfigSeeder.getBrowserUserDataDir(filesDir), "DevToolsActivePort"))
                val secretWsPath = router.getBrowserWsPath()
                assertTrue(
                    "secret ws path starts with /devtools/browser/",
                    secretWsPath.startsWith("/devtools/browser/")
                        && secretWsPath.length > "/devtools/browser/".length + 16,
                )
                assertEq("DevToolsActivePort updated with secret path", "$routerPort\n$secretWsPath\n", activePortTxt)

                // 1. Built-in HTTP /json/version & /json/list rewrite (no secret leaked)
                val verResp = httpGet("127.0.0.1", routerPort, "/json/version")
                assertContains("builtin version ws host rewritten", "ws://127.0.0.1:$routerPort/devtools/browser", verResp)
                assertFalse("version response does not leak router secret", verResp.contains(router.getBrowserWsSecret()))
                assertEq("router mode builtin", "builtin", router.getActiveBackendMode())

                val listResp = httpGet("127.0.0.1", routerPort, "/json/list")
                assertContains("builtin list ws host rewritten", "ws://127.0.0.1:$routerPort/devtools/page/PAGE1", listResp)

                // 2. Built-in WebSocket echo via DevToolsActivePort secret path
                Socket(InetAddress.getByName("127.0.0.1"), routerPort).use { ws ->
                    ws.soTimeout = 3000
                    performClientWsHandshake(ws.getOutputStream(), ws.getInputStream(), secretWsPath, "127.0.0.1:$routerPort")
                    RelayWebSocket.writeMaskedTextFrame(ws.getOutputStream(), "ping-builtin")
                    assertEq("builtin ws echo", "echo:ping-builtin", RelayWebSocket.readFrame(ws.getInputStream())!!.text())
                }

                // 2b. Security checks on router: Origin rejection, Host validation, secret path enforcement
                val originHttpResp = sendRawHttp(
                    routerPort,
                    "GET /json/version HTTP/1.1\r\nHost: 127.0.0.1:$routerPort\r\nOrigin: https://evil.com\r\nConnection: close\r\n\r\n",
                )
                assertContains("HTTP Origin header rejected 403", "HTTP/1.1 403 Forbidden", originHttpResp)

                val originWsResp = sendRawHttp(
                    routerPort,
                    "GET $secretWsPath HTTP/1.1\r\nHost: 127.0.0.1:$routerPort\r\nOrigin: https://evil.com\r\n" +
                        "Upgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: MTIzNDU2Nzg5MDEyMzQ1Ng==\r\n" +
                        "Sec-WebSocket-Version: 13\r\n\r\n",
                )
                assertContains("WS Origin header rejected 403", "HTTP/1.1 403 Forbidden", originWsResp)

                val badHostResp = sendRawHttp(
                    routerPort,
                    "GET /json/version HTTP/1.1\r\nHost: attacker.com:$routerPort\r\nConnection: close\r\n\r\n",
                )
                assertContains("DNS rebinding Host rejected 403", "HTTP/1.1 403 Forbidden", badHostResp)

                val badHostWsResp = sendRawHttp(
                    routerPort,
                    "GET $secretWsPath HTTP/1.1\r\nHost: 127.0.0.1.evil.com:$routerPort\r\n" +
                        "Upgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: MTIzNDU2Nzg5MDEyMzQ1Ng==\r\n" +
                        "Sec-WebSocket-Version: 13\r\n\r\n",
                )
                assertContains("WS DNS rebinding Host rejected 403", "HTTP/1.1 403 Forbidden", badHostWsResp)

                val bareWsResp = sendRawHttp(
                    routerPort,
                    "GET /devtools/browser HTTP/1.1\r\nHost: 127.0.0.1:$routerPort\r\n" +
                        "Upgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: MTIzNDU2Nzg5MDEyMzQ1Ng==\r\n" +
                        "Sec-WebSocket-Version: 13\r\n\r\n",
                )
                assertContains("bare /devtools/browser WS rejected 403", "HTTP/1.1 403 Forbidden", bareWsResp)

                val wrongSecretWsResp = sendRawHttp(
                    routerPort,
                    "GET /devtools/browser/wrong-secret HTTP/1.1\r\nHost: 127.0.0.1:$routerPort\r\n" +
                        "Upgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: MTIzNDU2Nzg5MDEyMzQ1Ng==\r\n" +
                        "Sec-WebSocket-Version: 13\r\n\r\n",
                )
                assertContains("wrong secret WS rejected 403", "HTTP/1.1 403 Forbidden", wrongSecretWsResp)

                val unauthPageWsResp = sendRawHttp(
                    routerPort,
                    "GET /devtools/page/PAGE1 HTTP/1.1\r\nHost: 127.0.0.1:$routerPort\r\n" +
                        "Upgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: MTIzNDU2Nzg5MDEyMzQ1Ng==\r\n" +
                        "Sec-WebSocket-Version: 13\r\n\r\n",
                )
                assertContains("unauthenticated /devtools/page WS rejected 403", "HTTP/1.1 403 Forbidden", unauthPageWsResp)

                // 3. Spin up external Chrome CDP server with UUID browser path and point external_cdp_port at it
                externalServer = startMockCdpServer(exec, "/devtools/browser/ext-uuid-123", externalSawWsPath)
                writeUtf8(extPortFile, "${externalServer.localPort}\n")

                val extVerResp = httpGet("127.0.0.1", routerPort, "/json/version")
                assertContains(
                    "external version ws path rewritten",
                    "ws://127.0.0.1:$routerPort/devtools/browser/ext-uuid-123",
                    extVerResp,
                )
                assertEq("router mode external", "external", router.getActiveBackendMode())

                // 4. Client requesting DevToolsActivePort secret path gets routed to /devtools/browser/ext-uuid-123
                Socket(InetAddress.getByName("127.0.0.1"), routerPort).use { ws ->
                    ws.soTimeout = 3000
                    performClientWsHandshake(ws.getOutputStream(), ws.getInputStream(), secretWsPath, "127.0.0.1:$routerPort")
                    RelayWebSocket.writeMaskedTextFrame(ws.getOutputStream(), "ping-ext")
                    assertEq("external ws echo", "echo:ping-ext", RelayWebSocket.readFrame(ws.getInputStream())!!.text())
                    assertEq("external ws path rewritten", "/devtools/browser/ext-uuid-123", externalSawWsPath.get())
                }
            } finally {
                router.stop()
                IoUtil.closeQuietly(builtinServer)
                IoUtil.closeQuietly(externalServer)
                exec.shutdownNow()
                deleteRecursive(root)
            }
        }

        @Throws(IOException::class)
        private fun startMockCdpServer(
            exec: ExecutorService,
            browserWsPath: String,
            seenWsPath: AtomicReference<String?>?,
        ): ServerSocket {
            val ss = ServerSocket(0, 16, InetAddress.getByName("127.0.0.1"))
            val p = ss.localPort
            exec.submit {
                while (!ss.isClosed) {
                    try {
                        ss.accept().use { s ->
                            val input = s.getInputStream()
                            val out = s.getOutputStream()
                            val reqLine = readAsciiLine(input) ?: return@use
                            val headers = readRemainingHeaders(input)
                            val path = reqLine.split(" ")[1]
                            if ("websocket".equals(headerIgnoreCase(headers, "upgrade"), ignoreCase = true)) {
                                seenWsPath?.set(path)
                                RelayWebSocket.performServerHandshake(out, headers)
                                while (true) {
                                    val f = RelayWebSocket.readFrame(input)
                                    if (f == null || f.opcode == RelayWebSocket.OP_CLOSE) {
                                        break
                                    }
                                    if (f.opcode == RelayWebSocket.OP_TEXT) {
                                        RelayWebSocket.writeTextFrame(out, "echo:${f.text()}")
                                    }
                                }
                            } else if ("/json/version" == path) {
                                val body = "{\"Browser\":\"Chrome/149.0\",\"webSocketDebuggerUrl\":\"ws://127.0.0.1:$p$browserWsPath\"}"
                                writeHttpJson(out, body)
                            } else if ("/json/list" == path || "/json" == path) {
                                val body = "[{\"id\":\"PAGE1\",\"type\":\"page\",\"url\":\"about:blank\"," +
                                    "\"webSocketDebuggerUrl\":\"ws://127.0.0.1:$p/devtools/page/PAGE1\"}]"
                                writeHttpJson(out, body)
                            }
                        }
                    } catch (_: IOException) {
                    }
                }
            }
            return ss
        }

        @Throws(IOException::class)
        private fun writeHttpJson(out: OutputStream, json: String) {
            val b = json.toByteArray(StandardCharsets.UTF_8)
            val head = "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: ${b.size}\r\nConnection: close\r\n\r\n"
            out.write(head.toByteArray(StandardCharsets.US_ASCII))
            out.write(b)
            out.flush()
        }

        private fun testUrlSchemeAndHostSecurityPolicies() {
            // Allowed URLs
            assertTrue("http allowed", CdpJsonUtil.isAllowedNavigationUrl("http://example.com"))
            assertTrue("https allowed", CdpJsonUtil.isAllowedNavigationUrl("https://example.com/a?b=1"))
            assertTrue("HTTP uppercase allowed", CdpJsonUtil.isAllowedNavigationUrl("HTTP://127.0.0.1:8080/"))
            assertTrue("about:blank allowed", CdpJsonUtil.isAllowedNavigationUrl("about:blank"))
            assertTrue("ABOUT:BLANK allowed", CdpJsonUtil.isAllowedNavigationUrl("ABOUT:BLANK"))

            // Disallowed URLs
            val badUrls = arrayOf(
                null,
                "",
                "   ",
                "file:///etc/passwd",
                "FILE:///data/user/0/com.paragrav/files/logs/gateway.token",
                "content://com.paragrav.fileprovider/root/secret",
                "javascript:alert(1)",
                "JavaScript:fetch('http://127.0.0.1:45260')",
                "data:text/html,<script>alert(1)</script>",
                "blob:https://example.com/uuid",
                "about:srcdoc",
                "chrome://settings",
                "intent://scan/#Intent;end",
                "http:///no-host",
                "https://\nexample.com",
            )
            for (u in badUrls) {
                assertFalse("disallowed navigation URL <$u>", CdpJsonUtil.isAllowedNavigationUrl(u))
            }

            // Interactive address bar normalization
            assertEq(
                "bare host normalized to https",
                "https://example.com/docs",
                CdpJsonUtil.normalizeUserNavigationUrl("example.com/docs"),
            )
            assertEq(
                "host:port normalized to https",
                "https://localhost:3000/app",
                CdpJsonUtil.normalizeUserNavigationUrl("localhost:3000/app"),
            )
            assertEq("about:blank preserved", "about:blank", CdpJsonUtil.normalizeUserNavigationUrl("about:blank"))
            assertEq("file:// rejected by normalize", null, CdpJsonUtil.normalizeUserNavigationUrl("file:///etc/passwd"))
            assertEq("javascript: rejected by normalize", null, CdpJsonUtil.normalizeUserNavigationUrl("javascript:alert(1)"))
            assertEq("data: rejected by normalize", null, CdpJsonUtil.normalizeUserNavigationUrl("data:text/html,hi"))
            assertEq("content:// rejected by normalize", null, CdpJsonUtil.normalizeUserNavigationUrl("content://settings/secure"))

            // Loopback Host header validation
            assertTrue("Host 127.0.0.1:45270", CdpJsonUtil.isAllowedLoopbackHostHeader("127.0.0.1:45270"))
            assertTrue("Host 127.0.0.1", CdpJsonUtil.isAllowedLoopbackHostHeader("127.0.0.1"))
            assertTrue("Host localhost:45270", CdpJsonUtil.isAllowedLoopbackHostHeader("localhost:45270"))
            assertTrue("Host LOCALHOST", CdpJsonUtil.isAllowedLoopbackHostHeader("LOCALHOST"))
            assertFalse("Host evil.com", CdpJsonUtil.isAllowedLoopbackHostHeader("evil.com"))
            assertFalse("Host evil.com:45270", CdpJsonUtil.isAllowedLoopbackHostHeader("evil.com:45270"))
            assertFalse("Host 127.0.0.1.evil.com:45270", CdpJsonUtil.isAllowedLoopbackHostHeader("127.0.0.1.evil.com:45270"))
            assertFalse("Host localhost.evil.com", CdpJsonUtil.isAllowedLoopbackHostHeader("localhost.evil.com"))
            assertFalse("Host empty", CdpJsonUtil.isAllowedLoopbackHostHeader(""))
            assertFalse("Host invalid port", CdpJsonUtil.isAllowedLoopbackHostHeader("127.0.0.1:70000"))
        }

        private fun testV242PasswordManagersPasteAndUploadGuards() {
            // 1. All 16 canonical password manager domains blocked across exact, regional, subdomain, www, and blob: URLs
            assertEq("exact 16 protected password manager hosts", 16, CdpJsonUtil.PROTECTED_PASSWORD_MANAGER_HOSTS.size)
            for (domain in CdpJsonUtil.PROTECTED_PASSWORD_MANAGER_HOSTS) {
                assertTrue("exact host blocked: $domain", CdpJsonUtil.isProtectedPasswordManagerUrl("https://$domain/vault"))
                assertTrue("www host blocked: $domain", CdpJsonUtil.isProtectedPasswordManagerUrl("https://www.$domain/"))
                assertTrue("subdomain blocked: $domain", CdpJsonUtil.isProtectedPasswordManagerUrl("https://app.$domain:8443/login"))
                assertTrue("trailing dot blocked: $domain", CdpJsonUtil.isProtectedPasswordManagerUrl("https://$domain./"))
                assertFalse("agent navigation blocks $domain", CdpJsonUtil.isAllowedAgentNavigationUrl("https://$domain/"))
            }
            assertTrue(
                "userinfo spoofing caught",
                CdpJsonUtil.isProtectedPasswordManagerUrl("https://safe.example@1password.com/signin"),
            )
            assertTrue(
                "blob: wrapped vault caught",
                CdpJsonUtil.isProtectedPasswordManagerUrl("blob:https://vault.bitwarden.com/uuid-1"),
            )

            // Non-vault domains must NOT be false-positived
            val allowedAgentUrls = arrayOf(
                "about:blank",
                "https://example.com",
                "https://my1password.com/blog",
                "https://proton.me/mail",
                "https://keepersecurity.us/",
                "https://google.com/search?q=passwords",
                "http://127.0.0.1:3000/login",
            )
            for (u in allowedAgentUrls) {
                assertFalse("non-vault not flagged: $u", CdpJsonUtil.isProtectedPasswordManagerUrl(u))
                assertTrue("agent navigation allows: $u", CdpJsonUtil.isAllowedAgentNavigationUrl(u))
            }

            // 2. Agent paste shortcut blocking (Ctrl+V, Meta/Cmd+V, Shift+Insert, Paste key/code, Blink paste* commands)
            val blockedPasteParams = arrayOf(
                "{\"type\":\"keyDown\",\"key\":\"v\",\"code\":\"KeyV\",\"modifiers\":2}",
                "{\"type\":\"rawKeyDown\",\"key\":\"V\",\"code\":\"KeyV\",\"modifiers\":4,\"windowsVirtualKeyCode\":86}",
                "{\"type\":\"keyDown\",\"modifiers\":2,\"windowsVirtualKeyCode\":86}",
                "{\"type\":\"keyDown\",\"modifiers\":4,\"nativeVirtualKeyCode\":86}",
                "{\"type\":\"keyDown\",\"key\":\"Insert\",\"code\":\"Insert\",\"modifiers\":8}",
                "{\"type\":\"keyDown\",\"modifiers\":8,\"windowsVirtualKeyCode\":45}",
                "{\"type\":\"keyDown\",\"key\":\"Paste\",\"code\":\"Paste\",\"modifiers\":0}",
                "{\"type\":\"keyDown\",\"key\":\"v\",\"commands\":[\"pasteAndMatchStyle\"]}",
                "{\"type\":\"keyDown\",\"commands\":[\"Paste\"]}",
            )
            for (p in blockedPasteParams) {
                assertTrue("paste event blocked: $p", CdpJsonUtil.isBlockedAgentPasteKeyEvent(p))
            }

            val allowedKeyParams = arrayOf(
                "{\"type\":\"keyDown\",\"key\":\"v\",\"code\":\"KeyV\",\"modifiers\":0}",
                "{\"type\":\"keyDown\",\"key\":\"V\",\"code\":\"KeyV\",\"modifiers\":8}",
                "{\"type\":\"keyDown\",\"key\":\"c\",\"code\":\"KeyC\",\"modifiers\":2,\"windowsVirtualKeyCode\":67}",
                "{\"type\":\"keyDown\",\"key\":\"a\",\"code\":\"KeyA\",\"modifiers\":4,\"windowsVirtualKeyCode\":65}",
                "{\"type\":\"keyDown\",\"key\":\"Insert\",\"code\":\"Insert\",\"modifiers\":0,\"windowsVirtualKeyCode\":45}",
                "{\"type\":\"keyDown\",\"key\":\"Enter\",\"commands\":[\"insertNewline\"]}",
            )
            for (p in allowedKeyParams) {
                assertFalse("normal key event allowed: $p", CdpJsonUtil.isBlockedAgentPasteKeyEvent(p))
            }

            // 3. String array extraction & upload file path guard
            val files = CdpJsonUtil.extractStringArrayField(
                "{\"nodeId\":7,\"files\":[\"/sdcard/Download/photo.png\",\"/tmp/doc.pdf\"]}",
                "files",
            )
            assertEq("extractStringArrayField size", 2, files.size)
            assertEq("extractStringArrayField[0]", "/sdcard/Download/photo.png", files[0])
            assertEq("extractStringArrayField[1]", "/tmp/doc.pdf", files[1])

            assertFalse("normal screenshot upload allowed", CdpJsonUtil.isBlockedAgentUploadFilePath("/sdcard/Download/screen.png"))
            assertFalse("artifact screenshot upload allowed", CdpJsonUtil.isBlockedAgentUploadFilePath("/data/user/0/com.paragrav/files/.gemini/antigravity/brain/conv/img.png"))
            assertTrue("oauth token upload blocked", CdpJsonUtil.isBlockedAgentUploadFilePath("/data/user/0/com.paragrav/files/.gemini/jetski-standalone-oauth-token"))
            assertTrue("vault accounts json blocked", CdpJsonUtil.isBlockedAgentUploadFilePath("/data/user/0/com.paragrav/files/.gemini/agy-google-accounts.json"))
            assertTrue("gateway token upload blocked", CdpJsonUtil.isBlockedAgentUploadFilePath("/data/user/0/com.paragrav/files/logs/gateway.token"))
            assertTrue("shared_prefs upload blocked", CdpJsonUtil.isBlockedAgentUploadFilePath("/data/user/0/com.paragrav/shared_prefs/agy_ai_models_prefs.xml"))
            assertTrue("/proc upload blocked", CdpJsonUtil.isBlockedAgentUploadFilePath("/proc/self/environ"))
            assertTrue("path traversal upload blocked", CdpJsonUtil.isBlockedAgentUploadFilePath("/sdcard/Download/../../etc/hosts"))
            assertTrue("file: URI upload blocked", CdpJsonUtil.isBlockedAgentUploadFilePath("file:///etc/passwd"))
        }

        @Throws(IOException::class)
        private fun sendRawHttp(port: Int, rawReq: String): String {
            Socket(InetAddress.getByName("127.0.0.1"), port).use { s ->
                s.soTimeout = 3000
                val out = s.getOutputStream()
                out.write(rawReq.toByteArray(StandardCharsets.US_ASCII))
                out.flush()
                return String(IoUtil.readAllBytes(s.getInputStream()), StandardCharsets.UTF_8)
            }
        }

        @Throws(IOException::class)
        private fun httpGet(host: String, port: Int, path: String): String {
            Socket(InetAddress.getByName(host), port).use { s ->
                s.soTimeout = 3000
                val out = s.getOutputStream()
                out.write(
                    "GET $path HTTP/1.1\r\nHost: $host:$port\r\nConnection: close\r\n\r\n"
                        .toByteArray(StandardCharsets.US_ASCII),
                )
                out.flush()
                return String(IoUtil.readAllBytes(s.getInputStream()), StandardCharsets.UTF_8)
            }
        }

        @Throws(IOException::class)
        private fun performClientWsHandshake(
            out: OutputStream,
            inStream: InputStream,
            path: String,
            host: String,
        ) {
            val key = RelayCodec.base64Encode("1234567890123456".toByteArray(StandardCharsets.US_ASCII))
            val req = "GET $path HTTP/1.1\r\n" +
                "Host: $host\r\n" +
                "Upgrade: websocket\r\n" +
                "Connection: Upgrade\r\n" +
                "Sec-WebSocket-Key: $key\r\n" +
                "Sec-WebSocket-Version: 13\r\n\r\n"
            out.write(req.toByteArray(StandardCharsets.US_ASCII))
            out.flush()
            val status = readAsciiLine(inStream)
            if (status == null || !status.contains(" 101")) {
                throw IOException("Expected 101 Switching Protocols, got: $status")
            }
            readRemainingHeaders(inStream)
        }

        @Throws(IOException::class)
        private fun readHttpRequestHeaders(inStream: InputStream): Map<String, String> {
            readAsciiLine(inStream)
            return readRemainingHeaders(inStream)
        }

        @Throws(IOException::class)
        private fun readRemainingHeaders(inStream: InputStream): Map<String, String> {
            val headers = LinkedHashMap<String, String>()
            var line: String?
            while (readAsciiLine(inStream).also { line = it } != null && line!!.isNotEmpty()) {
                val cur = line
                val idx = cur.indexOf(':')
                if (idx > 0) {
                    headers[cur.substring(0, idx).trim()] = cur.substring(idx + 1).trim()
                }
            }
            return headers
        }

        private fun headerIgnoreCase(headers: Map<String, String>, key: String): String? {
            for ((k, v) in headers) {
                if (key.equals(k, ignoreCase = true)) {
                    return v
                }
            }
            return null
        }

        @Throws(IOException::class)
        private fun readAsciiLine(inStream: InputStream): String? {
            val baos = ByteArrayOutputStream()
            var b: Int
            while (inStream.read().also { b = it } != -1) {
                if (b == '\n'.code) {
                    break
                }
                if (b != '\r'.code) {
                    baos.write(b)
                }
            }
            if (b == -1 && baos.size() == 0) {
                return null
            }
            return String(baos.toByteArray(), StandardCharsets.US_ASCII)
        }

        @Throws(IOException::class)
        private fun readUtf8(f: File): String =
            String(Files.readAllBytes(f.toPath()), StandardCharsets.UTF_8)

        @Throws(IOException::class)
        private fun writeUtf8(f: File, s: String) {
            f.parentFile?.mkdirs()
            FileOutputStream(f).use { out ->
                out.write(s.toByteArray(StandardCharsets.UTF_8))
            }
        }

        private fun deleteRecursive(f: File?) {
            if (f == null || !f.exists()) {
                return
            }
            if (f.isDirectory) {
                f.listFiles()?.forEach { deleteRecursive(it) }
            }
            f.delete()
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

        private fun testTabManagerSingletonRecreatesAfterDestroyAll() {
            val first = AgentBrowserTabManager.getOrCreateForTest()
            assertFalse("first instance not destroyed", first.isDestroyed())
            assertTrue("peekInstance returns first", AgentBrowserTabManager.peekInstance() === first)

            first.destroyAll()
            assertTrue("first instance marked destroyed", first.isDestroyed())
            assertEq("peekInstance cleared after destroyAll", null, AgentBrowserTabManager.peekInstance())

            val second = AgentBrowserTabManager.getOrCreateForTest()
            assertTrue("second instance is distinct from destroyed first", second !== first)
            assertFalse("second instance is usable (not destroyed)", second.isDestroyed())
            assertTrue("peekInstance returns fresh second instance", AgentBrowserTabManager.peekInstance() === second)

            // Redundant destroyAll() on stale first instance must not clear active second singleton.
            first.destroyAll()
            assertTrue("stale destroyAll preserves active singleton", AgentBrowserTabManager.peekInstance() === second)
            assertFalse("active second instance remains usable", second.isDestroyed())

            second.destroyAll()
            assertEq("peekInstance cleared after final destroyAll", null, AgentBrowserTabManager.peekInstance())
        }
    }
}

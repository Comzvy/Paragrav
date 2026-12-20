package com.paragrav.gateway

import com.paragrav.net.TcpKeepAlive
import org.junit.Test
import java.io.ByteArrayInputStream
import java.io.ByteArrayOutputStream
import java.io.FileDescriptor
import java.io.IOException
import java.io.InputStream
import java.io.OutputStream
import java.net.InetAddress
import java.net.InetSocketAddress
import java.net.ServerSocket
import java.net.Socket
import java.nio.charset.StandardCharsets
import java.util.Locale
import java.util.concurrent.AbstractExecutorService
import java.util.concurrent.CountDownLatch
import java.util.concurrent.Executors
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicReference

/**
 * Pure-JVM unit & loopback socket test suite for [LoopbackHttpProxy].
 */
class LoopbackHttpProxyTest {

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

    private fun assertStartsWith(label: String, prefix: String, actual: String?) {
        if (actual == null || !actual.startsWith(prefix)) {
            throw AssertionError("$label: expected prefix <$prefix> but got <$actual>")
        }
        passed++
    }

    private fun testInvalidConnectTargetsReturn400() {
        val badTargets = arrayOf(
            null,
            "",
            "   ",
            "example.com",
            ":443",
            "example.com:",
            "example.com:0",
            "example.com:65536",
            "example.com:abc",
            "example.com:+443",
            "example.com:-1",
            "[::1]",
            "[]:443",
            "[::1:443",
            "::1:443",
            "bad host:443",
            "bad\nhost:443",
            "example.com/path:443",
        )
        for (target in badTargets) {
            val out = ByteArrayOutputStream()
            LoopbackHttpProxy.handleConnect(target, null, null, null, out, 45260, null)
            val resp = String(out.toByteArray(), StandardCharsets.US_ASCII)
            assertEq(
                "400 on bad CONNECT target <$target>",
                "HTTP/1.1 400 Bad Request\r\nConnection: close\r\n\r\n",
                resp,
            )
        }
    }

    private fun testInvalidForwardUrlsReturn400() {
        val badUrls = arrayOf(
            null,
            "",
            "/cloudcode/v1",
            "https://example.com/foo",
            "ftp://example.com/foo",
            "http://",
            "http:///path",
            "http://example.com:0/foo",
            "http://example.com:70000/foo",
            "http://example.com:bad/foo",
            "http://bad host/foo",
            "http://[::1/foo",
            "http://user@example.com/foo",
        )
        for (url in badUrls) {
            val out = ByteArrayOutputStream()
            LoopbackHttpProxy.handleHttpForward("GET", url, null, null, out, 45260)
            val resp = String(out.toByteArray(), StandardCharsets.US_ASCII)
            assertEq(
                "400 on bad HTTP URL <$url>",
                "HTTP/1.1 400 Bad Request\r\nConnection: close\r\n\r\n",
                resp,
            )
        }
    }

    private fun testSelfLoopPreventionReturns403() {
        val selfPort = 45260
        val connectLoops = arrayOf(
            "127.0.0.1:45260",
            "localhost:45260",
            "LOCALHOST:45260",
            "[::1]:45260",
            "0.0.0.0:45260",
        )
        for (target in connectLoops) {
            val out = ByteArrayOutputStream()
            LoopbackHttpProxy.handleConnect(target, null, null, null, out, selfPort, null)
            val resp = String(out.toByteArray(), StandardCharsets.US_ASCII)
            assertEq(
                "403 on CONNECT self-loop <$target>",
                "HTTP/1.1 403 Forbidden\r\nConnection: close\r\n\r\n",
                resp,
            )
        }

        val forwardLoops = arrayOf(
            "http://127.0.0.1:45260/gateway/status",
            "http://localhost:45260/v1/models",
            "http://[::1]:45260/cloudcode",
            "http://0.0.0.0:45260/test",
        )
        for (url in forwardLoops) {
            val out = ByteArrayOutputStream()
            LoopbackHttpProxy.handleHttpForward("GET", url, null, null, out, selfPort)
            val resp = String(out.toByteArray(), StandardCharsets.US_ASCII)
            assertEq(
                "403 on HTTP self-loop <$url>",
                "HTTP/1.1 403 Forbidden\r\nConnection: close\r\n\r\n",
                resp,
            )
        }
    }

    @Throws(Exception::class)
    private fun testPrivateAndLoopbackSsrfBlocked403() {
        val blockedConnectTargets = arrayOf(
            "127.0.0.1:45270",
            "127.0.0.2:80",
            "127.255.255.254:8080",
            "localhost:45257",
            "LOCALHOST.:45270",
            "sub.localhost:80",
            "[::1]:45257",
            "[0:0:0:0:0:0:0:1]:45270",
            "0.0.0.0:80",
            "[::]:80",
            "10.0.0.1:80",
            "10.255.255.1:443",
            "172.16.0.1:80",
            "172.31.255.254:443",
            "192.168.1.1:80",
            "169.254.169.254:80",
            "[fc00::1]:443",
            "[fd12:3456::1]:80",
            "[fe80::1]:80",
            "[fe80::1%eth0]:80",
            "[::ffff:127.0.0.1]:45270",
            "[::ffff:10.0.0.1]:80",
            "[::ffff:169.254.169.254]:80",
        )
        for (target in blockedConnectTargets) {
            val out = ByteArrayOutputStream()
            LoopbackHttpProxy.handleConnect(target, null, null, null, out, 45260, null)
            val resp = String(out.toByteArray(), StandardCharsets.US_ASCII)
            assertEq(
                "403 on CONNECT SSRF target <$target>",
                "HTTP/1.1 403 Forbidden\r\nConnection: close\r\n\r\n",
                resp,
            )
        }

        val blockedForwardUrls = arrayOf(
            "http://127.0.0.1:45270/json/version",
            "http://localhost:45257/",
            "http://10.0.0.1:80/admin",
            "http://172.16.0.5:8080/",
            "http://192.168.0.1/",
            "http://169.254.169.254/latest/meta-data/",
            "http://[::1]:45257/",
            "http://[fc00::1]:80/",
            "http://[fe80::1]:80/",
            "http://[::ffff:127.0.0.1]:45270/json",
        )
        for (url in blockedForwardUrls) {
            val out = ByteArrayOutputStream()
            LoopbackHttpProxy.handleHttpForward("GET", url, null, null, out, 45260)
            val resp = String(out.toByteArray(), StandardCharsets.US_ASCII)
            assertEq(
                "403 on HTTP SSRF url <$url>",
                "HTTP/1.1 403 Forbidden\r\nConnection: close\r\n\r\n",
                resp,
            )
        }

        // Verify public internet IPs are NOT blocked
        val allowedPublicIps = arrayOf(
            "8.8.8.8",
            "1.1.1.1",
            "142.250.190.46",
            "172.15.255.255",
            "172.32.0.1",
            "192.167.255.255",
            "192.169.0.1",
            "2606:4700:4700::1111",
        )
        for (ip in allowedPublicIps) {
            val addr = InetAddress.getByName(ip)
            assertFalse("public IP allowed <$ip>", LoopbackHttpProxy.isBlockedAddress(addr))
        }

        // Verify IPv6 ULA & NAT64-mapped private addresses are blocked
        assertTrue("ULA fc00::1 blocked", LoopbackHttpProxy.isBlockedAddress(InetAddress.getByName("fc00::1")))
        assertTrue("ULA fdff::1 blocked", LoopbackHttpProxy.isBlockedAddress(InetAddress.getByName("fdff::1")))
        assertTrue(
            "NAT64 127.0.0.1 blocked",
            LoopbackHttpProxy.isBlockedAddress(InetAddress.getByName("64:ff9b::7f00:1")),
        )
        assertFalse(
            "NAT64 8.8.8.8 allowed",
            LoopbackHttpProxy.isBlockedAddress(InetAddress.getByName("64:ff9b::808:808")),
        )
    }

    @Throws(Exception::class)
    private fun testConnectBadGateway502() {
        val closedPort = ServerSocket(0, 1, InetAddress.getByName("127.0.0.1")).use { it.localPort }
        val out = ByteArrayOutputStream()
        LoopbackHttpProxy.handleConnect("127.0.0.1:$closedPort", null, null, null, out, 45260, null, true)
        val resp = String(out.toByteArray(), StandardCharsets.US_ASCII)
        assertEq(
            "502 on refused CONNECT upstream",
            "HTTP/1.1 502 Bad Gateway\r\nConnection: close\r\n\r\n",
            resp,
        )

        val fwdOut = ByteArrayOutputStream()
        LoopbackHttpProxy.handleHttpForward(
            "GET",
            "http://127.0.0.1:$closedPort/test",
            null,
            null,
            fwdOut,
            45260,
            true,
        )
        val fwdResp = String(fwdOut.toByteArray(), StandardCharsets.US_ASCII)
        assertEq(
            "502 on refused HTTP forward upstream",
            "HTTP/1.1 502 Bad Gateway\r\nConnection: close\r\n\r\n",
            fwdResp,
        )
    }

    @Throws(Exception::class)
    private fun testConnectTunnelRoundTrip() {
        val executor = Executors.newCachedThreadPool()
        try {
            ServerSocket(0, 4, InetAddress.getByName("127.0.0.1")).use { upstreamServer ->
                ServerSocket(0, 4, InetAddress.getByName("127.0.0.1")).use { proxyServer ->
                    val upstreamPort = upstreamServer.localPort
                    val proxyPort = proxyServer.localPort

                    val upstreamReceived = AtomicReference<ByteArray>()
                    val upstreamDone = CountDownLatch(1)

                    val upstreamTask = executor.submit {
                        try {
                            upstreamServer.accept().use { s ->
                                s.getInputStream().use { input ->
                                    s.getOutputStream().use { out ->
                                        // Server-speaks-first greeting, then reads until client half-close EOF
                                        out.write("HELLO-UPSTREAM\n".toByteArray(StandardCharsets.UTF_8))
                                        out.flush()

                                        val baos = ByteArrayOutputStream()
                                        val buf = ByteArray(4096)
                                        while (true) {
                                            val n = input.read(buf)
                                            if (n == -1) break
                                            baos.write(buf, 0, n)
                                        }
                                        val req = baos.toByteArray()
                                        upstreamReceived.set(req)

                                        out.write("ECHO:".toByteArray(StandardCharsets.UTF_8))
                                        out.write(req)
                                        out.flush()
                                        s.shutdownOutput()
                                    }
                                }
                            }
                        } catch (e: Exception) {
                            throw RuntimeException(e)
                        } finally {
                            upstreamDone.countDown()
                        }
                    }

                    val proxyTask = executor.submit {
                        try {
                            proxyServer.accept().use { client ->
                                client.getInputStream().use { input ->
                                    client.getOutputStream().use { out ->
                                        val reqLine = readLineAscii(input)!!
                                        val headers = LinkedHashMap<String, String>()
                                        while (true) {
                                            val line = readLineAscii(input)
                                            if (line == null || line.isEmpty()) break
                                            val c = line.indexOf(':')
                                            if (c > 0) {
                                                headers[line.substring(0, c).trim()] = line.substring(c + 1).trim()
                                            }
                                        }
                                        val parts = reqLine.split(' ')
                                        assertEq("CONNECT method", "CONNECT", parts[0])
                                        LoopbackHttpProxy.handleConnect(
                                            parts[1],
                                            headers,
                                            client,
                                            input,
                                            out,
                                            proxyPort,
                                            executor,
                                            true,
                                        )
                                    }
                                }
                            }
                        } catch (e: Exception) {
                            throw RuntimeException(e)
                        }
                    }

                    Socket().use { client ->
                        client.connect(InetSocketAddress("127.0.0.1", proxyPort), 5000)
                        client.soTimeout = 5000
                        val cOut = client.getOutputStream()
                        val cIn = client.getInputStream()

                        val connectReq = "CONNECT 127.0.0.1:$upstreamPort HTTP/1.1\r\n" +
                            "Host: 127.0.0.1:$upstreamPort\r\n" +
                            "Proxy-Connection: keep-alive\r\n\r\n"
                        cOut.write(connectReq.toByteArray(StandardCharsets.US_ASCII))
                        cOut.flush()

                        val statusLine = readLineAscii(cIn)
                        assertEq("CONNECT 200 status", "HTTP/1.1 200 Connection Established", statusLine)
                        val blank = readLineAscii(cIn)
                        assertEq("CONNECT blank terminator", "", blank)

                        val greeting = readLineAscii(cIn)
                        assertEq("upstream greeting over tunnel", "HELLO-UPSTREAM", greeting)

                        val payload = ByteArray(12_000) { i -> (i * 31 + 7).toByte() }
                        cOut.write(payload)
                        cOut.flush()
                        client.shutdownOutput()

                        val respBuf = ByteArrayOutputStream()
                        val buf = ByteArray(4096)
                        while (true) {
                            val n = cIn.read(buf)
                            if (n == -1) break
                            respBuf.write(buf, 0, n)
                        }
                        val allResp = respBuf.toByteArray()
                        val expectedPrefix = "ECHO:".toByteArray(StandardCharsets.UTF_8)
                        assertEq("tunneled response length", expectedPrefix.size + payload.size, allResp.size)
                        assertTrue(
                            "tunneled prefix matches",
                            expectedPrefix.contentEquals(allResp.copyOfRange(0, expectedPrefix.size)),
                        )
                        assertTrue(
                            "tunneled binary payload matches",
                            payload.contentEquals(allResp.copyOfRange(expectedPrefix.size, allResp.size)),
                        )
                    }

                    assertTrue("upstream finished", upstreamDone.await(5, TimeUnit.SECONDS))
                    upstreamTask.get(5, TimeUnit.SECONDS)
                    proxyTask.get(5, TimeUnit.SECONDS)
                    assertTrue("upstream received bytes", upstreamReceived.get() != null)
                }
            }
        } finally {
            executor.shutdownNow()
        }
    }

    @Throws(Exception::class)
    private fun testHttpForwardProxy() {
        val executor = Executors.newCachedThreadPool()
        try {
            ServerSocket(0, 4, InetAddress.getByName("127.0.0.1")).use { upstreamServer ->
                val upstreamPort = upstreamServer.localPort
                val rawCapturedRequest = AtomicReference<String>()

                val upstreamTask = executor.submit {
                    try {
                        upstreamServer.accept().use { s ->
                            s.getInputStream().use { input ->
                                s.getOutputStream().use { out ->
                                    s.soTimeout = 5000
                                    val head = StringBuilder()
                                    var contentLen = 0
                                    while (true) {
                                        val line = readLineAscii(input)
                                        if (line == null || line.isEmpty()) break
                                        head.append(line).append("\r\n")
                                        if (line.lowercase(Locale.US).startsWith("content-length:")) {
                                            contentLen = line.substring(15).trim().toInt()
                                        }
                                    }
                                    head.append("\r\n")
                                    val body = ByteArray(contentLen)
                                    var read = 0
                                    while (read < contentLen) {
                                        val r = input.read(body, read, contentLen - read)
                                        if (r == -1) break
                                        read += r
                                    }
                                    rawCapturedRequest.set(head.toString() + String(body, StandardCharsets.UTF_8))

                                    val respBody = "hello proxy".toByteArray(StandardCharsets.UTF_8)
                                    val resp = "HTTP/1.1 201 Created\r\n" +
                                        "X-Upstream: yes\r\n" +
                                        "Content-Length: ${respBody.size}\r\n" +
                                        "Connection: close\r\n\r\n"
                                    out.write(resp.toByteArray(StandardCharsets.US_ASCII))
                                    out.write(respBody)
                                    out.flush()
                                }
                            }
                        }
                    } catch (e: Exception) {
                        throw RuntimeException(e)
                    }
                }

                val headers = LinkedHashMap<String, String>()
                headers["Proxy-Connection"] = "keep-alive"
                headers["Proxy-Authorization"] = "Basic dXNlcjpwYXNz"
                headers["Connection"] = "keep-alive, X-Custom-Hop"
                headers["X-Custom-Hop"] = "drop-me"
                headers["Transfer-Encoding"] = "chunked"
                headers["Content-Type"] = "application/json"
                headers["X-Trace-Id"] = "trace-42"

                val reqBody = """{"hello":"world"}""".toByteArray(StandardCharsets.UTF_8)
                val clientOut = ByteArrayOutputStream()
                LoopbackHttpProxy.handleHttpForward(
                    "POST",
                    "http://127.0.0.1:$upstreamPort/items/create?dry=1#ignored",
                    headers,
                    reqBody,
                    clientOut,
                    45260,
                    true,
                )

                upstreamTask.get(5, TimeUnit.SECONDS)

                val captured = rawCapturedRequest.get()!!
                assertStartsWith("origin-form request line", "POST /items/create?dry=1 HTTP/1.1\r\n", captured)
                assertTrue("synthesized Host header", captured.contains("Host: 127.0.0.1:$upstreamPort\r\n"))
                assertTrue("forced Connection: close", captured.contains("Connection: close\r\n"))
                assertTrue("Content-Length matches body", captured.contains("Content-Length: ${reqBody.size}\r\n"))
                assertTrue("preserved custom header", captured.contains("X-Trace-Id: trace-42\r\n"))
                assertFalse("stripped Proxy-Connection", captured.contains("Proxy-Connection"))
                assertFalse("stripped Proxy-Authorization", captured.contains("Proxy-Authorization"))
                assertFalse("stripped X-Custom-Hop", captured.contains("X-Custom-Hop"))
                assertFalse("stripped Transfer-Encoding", captured.contains("Transfer-Encoding"))
                assertTrue("forwarded body matches", captured.endsWith("\r\n\r\n{\"hello\":\"world\"}"))

                val respStr = String(clientOut.toByteArray(), StandardCharsets.UTF_8)
                assertStartsWith("forwarded HTTP response status", "HTTP/1.1 201 Created\r\n", respStr)
                assertTrue("forwarded response header", respStr.contains("X-Upstream: yes\r\n"))
                assertTrue("forwarded response body", respStr.endsWith("\r\n\r\nhello proxy"))
            }
        } finally {
            executor.shutdownNow()
        }
    }

    @Throws(IOException::class)
    private fun readLineAscii(input: InputStream): String? {
        val baos = ByteArrayOutputStream()
        var b: Int
        while (true) {
            b = input.read()
            if (b == -1) break
            if (b == '\r'.code) {
                continue
            }
            if (b == '\n'.code) {
                break
            }
            baos.write(b)
        }
        if (b == -1 && baos.size() == 0) {
            return null
        }
        return String(baos.toByteArray(), StandardCharsets.US_ASCII)
    }

    @Throws(Exception::class)
    private fun testTcpKeepAliveAndConnectTunnelSocketTuning() {
        assertFalse("TcpKeepAlive.configure(null) returns false", TcpKeepAlive.configure(null))
        Socket().use { unconnected ->
            TcpKeepAlive.configure(unconnected)
            assertTrue("unconnected socket SO_KEEPALIVE enabled", unconnected.keepAlive)
        }

        val sockOpts = ArrayList<String>()
        val linuxOk = TcpKeepAlive.applyLinuxOptions(
            object : TcpKeepAlive.IntSockOptSetter {
                override fun set(level: Int, option: Int, value: Int) {
                    sockOpts.add("$level:$option=$value")
                }
            },
        )
        assertTrue("TcpKeepAlive.applyLinuxOptions succeeded", linuxOk)
        assertEq("4 Linux TCP options applied", 4, sockOpts.size)
        assertEq("opt[0] TCP_KEEPIDLE", "6:4=30", sockOpts[0])
        assertEq("opt[1] TCP_KEEPINTVL", "6:5=10", sockOpts[1])
        assertEq("opt[2] TCP_KEEPCNT", "6:6=3", sockOpts[2])
        assertEq("opt[3] TCP_USER_TIMEOUT", "6:18=60000", sockOpts[3])

        val userTimeoutErrOk = TcpKeepAlive.applyLinuxOptions(
            object : TcpKeepAlive.IntSockOptSetter {
                override fun set(level: Int, option: Int, value: Int) {
                    if (option == 18) throw IOException("ENOPROTOOPT")
                }
            },
        )
        assertTrue("TCP_USER_TIMEOUT failure tolerated", userTimeoutErrOk)

        val idleErrOk = TcpKeepAlive.applyLinuxOptions(
            object : TcpKeepAlive.IntSockOptSetter {
                override fun set(level: Int, option: Int, value: Int) {
                    if (option == 4) throw IOException("EPERM")
                }
            },
        )
        assertFalse("TCP_KEEPIDLE failure returns false", idleErrOk)

        ServerSocket(0, 5, InetAddress.getByName("127.0.0.1")).use { ss1 ->
            ServerSocket(0, 5, InetAddress.getByName("127.0.0.1")).use { ss2 ->
                Socket("127.0.0.1", ss1.localPort).use { clientSock ->
                    ss1.accept().use { clientPeer ->
                        Socket("127.0.0.1", ss2.localPort).use { upstreamSock ->
                            ss2.accept().use { upstreamPeer ->
                                clientSock.soTimeout = 3000
                                upstreamSock.soTimeout = 3000

                                LoopbackHttpProxy.configureTunnelSockets(clientSock, upstreamSock)

                                assertEq("client socket bounded idle timeout", LoopbackHttpProxy.TUNNEL_IDLE_TIMEOUT_MS, clientSock.soTimeout)
                                assertTrue("client socket TCP_NODELAY", clientSock.tcpNoDelay)
                                assertTrue("client socket SO_KEEPALIVE", clientSock.keepAlive)

                                assertEq("upstream socket bounded idle timeout", LoopbackHttpProxy.TUNNEL_IDLE_TIMEOUT_MS, upstreamSock.soTimeout)
                                assertTrue("upstream socket TCP_NODELAY", upstreamSock.tcpNoDelay)
                                assertTrue("upstream socket SO_KEEPALIVE", upstreamSock.keepAlive)

                                val androidSdk = TcpKeepAlive.getAndroidSdkInt()
                                if (androidSdk >= 29) {
                                    val pfdClass = Class.forName("android.os.ParcelFileDescriptor")
                                    val pfd = pfdClass.getMethod("fromSocket", Socket::class.java)
                                        .invoke(null, upstreamSock)
                                    try {
                                        val fd = pfdClass.getMethod("getFileDescriptor").invoke(pfd)
                                        val osClass = Class.forName("android.system.Os")
                                        val getsockoptInt = osClass.getMethod(
                                            "getsockoptInt",
                                            FileDescriptor::class.java,
                                            Int::class.java,
                                            Int::class.java,
                                        )
                                        assertEq("upstream TCP_KEEPIDLE", 30, getsockoptInt.invoke(null, fd, 6, 4))
                                        assertEq("upstream TCP_KEEPINTVL", 10, getsockoptInt.invoke(null, fd, 6, 5))
                                        assertEq("upstream TCP_KEEPCNT", 3, getsockoptInt.invoke(null, fd, 6, 6))
                                        assertEq(
                                            "upstream TCP_USER_TIMEOUT",
                                            60_000,
                                            getsockoptInt.invoke(null, fd, 6, 18),
                                        )
                                    } finally {
                                        pfdClass.getMethod("close").invoke(pfd)
                                    }
                                } else if (androidSdk >= 24) {
                                    val fd = upstreamSock.javaClass.getMethod("getFileDescriptor\$")
                                        .invoke(upstreamSock)
                                    val osClass = Class.forName("android.system.Os")
                                    val getsockoptInt = osClass.getMethod(
                                        "getsockoptInt",
                                        FileDescriptor::class.java,
                                        Int::class.java,
                                        Int::class.java,
                                    )
                                    assertEq(
                                        "upstream TCP_KEEPIDLE (API 24-28)",
                                        30,
                                        getsockoptInt.invoke(null, fd, 6, 4),
                                    )
                                    assertEq(
                                        "upstream TCP_KEEPINTVL (API 24-28)",
                                        10,
                                        getsockoptInt.invoke(null, fd, 6, 5),
                                    )
                                    assertEq(
                                        "upstream TCP_KEEPCNT (API 24-28)",
                                        3,
                                        getsockoptInt.invoke(null, fd, 6, 6),
                                    )
                                    assertEq(
                                        "upstream TCP_USER_TIMEOUT (API 24-28)",
                                        60_000,
                                        getsockoptInt.invoke(null, fd, 6, 18),
                                    )
                                } else if (androidSdk == 0) {
                                    val eso = Class.forName("jdk.net.ExtendedSocketOptions")
                                    val getOpt = Socket::class.java.getMethod(
                                        "getOption",
                                        Class.forName("java.net.SocketOption"),
                                    )
                                    assertEq(
                                        "upstream TCP_KEEPIDLE",
                                        30,
                                        getOpt.invoke(upstreamSock, eso.getField("TCP_KEEPIDLE").get(null)),
                                    )
                                    assertEq(
                                        "upstream TCP_KEEPINTERVAL",
                                        10,
                                        getOpt.invoke(upstreamSock, eso.getField("TCP_KEEPINTERVAL").get(null)),
                                    )
                                    assertEq(
                                        "upstream TCP_KEEPCOUNT",
                                        3,
                                        getOpt.invoke(upstreamSock, eso.getField("TCP_KEEPCOUNT").get(null)),
                                    )
                                }

                                upstreamSock.getOutputStream().write(0x5A)
                                upstreamSock.getOutputStream().flush()
                                assertEq(
                                    "upstream socket stays usable after tuning",
                                    0x5A,
                                    upstreamPeer.getInputStream().read(),
                                )
                                clientSock.getOutputStream().write(0x3C)
                                clientSock.getOutputStream().flush()
                                assertEq(
                                    "client socket stays usable after tuning",
                                    0x3C,
                                    clientPeer.getInputStream().read(),
                                )
                            }
                        }
                    }
                }
            }
        }
    }

    @Throws(Exception::class)
    private fun testConnectExecutorRejectionSendsClean502() {
        val upstreamAcceptPool = Executors.newSingleThreadExecutor()
        val rejectingExecutor = Executors.newSingleThreadExecutor()
        rejectingExecutor.shutdownNow()
        try {
            ServerSocket(0, 4, InetAddress.getByName("127.0.0.1")).use { upstreamServer ->
                val upstreamPort = upstreamServer.localPort
                val acceptTask = upstreamAcceptPool.submit {
                    try {
                        upstreamServer.accept().use { s ->
                            s.soTimeout = 3000
                            s.getInputStream().read()
                        }
                    } catch (_: IOException) {
                    }
                }

                val clientOut = ByteArrayOutputStream()
                val clientIn = ByteArrayInputStream(ByteArray(0))
                LoopbackHttpProxy.handleConnect(
                    "127.0.0.1:$upstreamPort",
                    null,
                    null,
                    clientIn,
                    clientOut,
                    45260,
                    rejectingExecutor,
                    true,
                )

                acceptTask.get(5, TimeUnit.SECONDS)
                val resp = String(clientOut.toByteArray(), StandardCharsets.US_ASCII)
                assertEq(
                    "rejecting executor sends clean 502 only",
                    "HTTP/1.1 502 Bad Gateway\r\nConnection: close\r\n\r\n",
                    resp,
                )
                assertFalse(
                    "rejecting executor never emits 200 before 502",
                    resp.contains("200 Connection Established"),
                )

                // Verify a direct same-thread ExecutorService (CallerRunsPolicy / Runnable::run) with a
                // real blocking client loopback socket does NOT deadlock waiting for client data before 200
                // and cleanly responds with 502 Bad Gateway (never 200).
                val directExecutor = object : AbstractExecutorService() {
                    @Volatile
                    private var shutdownFlag = false

                    override fun shutdown() {
                        shutdownFlag = true
                    }

                    override fun shutdownNow(): MutableList<Runnable> {
                        shutdownFlag = true
                        return mutableListOf()
                    }

                    override fun isShutdown(): Boolean = shutdownFlag

                    override fun isTerminated(): Boolean = shutdownFlag

                    override fun awaitTermination(timeout: Long, unit: TimeUnit): Boolean = true

                    override fun execute(command: Runnable) {
                        command.run()
                    }
                }
                val proxyHelperPool = Executors.newFixedThreadPool(2)
                try {
                    ServerSocket(0, 4, InetAddress.getByName("127.0.0.1")).use { proxyServer ->
                        val proxyPort = proxyServer.localPort
                        val upstreamAccept3 = proxyHelperPool.submit {
                            try {
                                upstreamServer.accept().use { s ->
                                    s.soTimeout = 3000
                                    s.getInputStream().read()
                                }
                            } catch (_: IOException) {
                            }
                        }
                        val proxyHandle = proxyHelperPool.submit {
                            try {
                                proxyServer.accept().use { client ->
                                    client.getInputStream().use { input ->
                                        client.getOutputStream().use { out ->
                                            LoopbackHttpProxy.handleConnect(
                                                "127.0.0.1:$upstreamPort",
                                                null,
                                                client,
                                                input,
                                                out,
                                                proxyPort,
                                                directExecutor,
                                                true,
                                            )
                                        }
                                    }
                                }
                            } catch (_: IOException) {
                            }
                        }
                        Socket().use { client ->
                            client.connect(InetSocketAddress("127.0.0.1", proxyPort), 3000)
                            client.soTimeout = 3000
                            // Client intentionally writes NOTHING (waiting for 200 Connection Established).
                            val got = ByteArrayOutputStream()
                            val buf = ByteArray(256)
                            while (true) {
                                val n = client.getInputStream().read(buf)
                                if (n == -1) break
                                got.write(buf, 0, n)
                            }
                            val directResp = String(got.toByteArray(), StandardCharsets.US_ASCII)
                            assertEq(
                                "direct same-thread executor sends clean 502 without deadlock",
                                "HTTP/1.1 502 Bad Gateway\r\nConnection: close\r\n\r\n",
                                directResp,
                            )
                            assertFalse(
                                "direct same-thread executor never emits 200",
                                directResp.contains("200 Connection Established"),
                            )
                        }
                        proxyHandle.get(3, TimeUnit.SECONDS)
                        upstreamAccept3.get(3, TimeUnit.SECONDS)
                    }
                } finally {
                    proxyHelperPool.shutdownNow()
                }

                // Also verify failure while writing 200 does NOT emit a trailing 502 and unblocks worker cleanly
                val livePool = Executors.newSingleThreadExecutor()
                try {
                    val acceptTask2 = upstreamAcceptPool.submit {
                        try {
                            upstreamServer.accept().use { s ->
                                s.soTimeout = 3000
                                s.getInputStream().read()
                            }
                        } catch (_: IOException) {
                        }
                    }
                    val partialCapture = ByteArrayOutputStream()
                    val failingAfterFirstByte = object : OutputStream() {
                        override fun write(b: Int) {
                            partialCapture.write(b)
                            throw IOException("broken pipe during 200")
                        }

                        override fun write(b: ByteArray, off: Int, len: Int) {
                            if (len > 0) {
                                partialCapture.write(b, off, minOf(len, 8))
                            }
                            throw IOException("broken pipe during 200")
                        }
                    }
                    LoopbackHttpProxy.handleConnect(
                        "127.0.0.1:$upstreamPort",
                        null,
                        null,
                        ByteArrayInputStream(ByteArray(0)),
                        failingAfterFirstByte,
                        45260,
                        livePool,
                        true,
                    )
                    acceptTask2.get(5, TimeUnit.SECONDS)
                    livePool.shutdown()
                    assertTrue(
                        "c2u worker exits cleanly after failed 200 write",
                        livePool.awaitTermination(3, TimeUnit.SECONDS),
                    )
                    val partial = String(partialCapture.toByteArray(), StandardCharsets.US_ASCII)
                    assertFalse("no 502 written after 200 write began", partial.contains("502"))
                } finally {
                    livePool.shutdownNow()
                }
            }
        } finally {
            upstreamAcceptPool.shutdownNow()
        }
    }

    @Throws(Exception::class)
    private fun testDualStackFallbackAndSsrfOnEveryAddress() {
        val v6a = InetAddress.getByName("2606:4700:4700::1111")
        val v6b = InetAddress.getByName("2606:4700:4700::1001")
        val v4a = InetAddress.getByName("1.1.1.1")
        val v4b = InetAddress.getByName("8.8.8.8")

        // 1. Interleaving orders alternate families immediately for fast IPv6->IPv4 / IPv4->IPv6 fallback
        val interleavedV6First = LoopbackHttpProxy.orderDualStackAddresses(arrayOf(v6a, v6b, v4a, v6a))
        assertEq("deduplicated interleaved length", 3, interleavedV6First.size)
        assertEq("v6-first[0]", v6a, interleavedV6First[0])
        assertEq("v6-first[1] falls back to v4 immediately", v4a, interleavedV6First[1])
        assertEq("v6-first[2] second v6", v6b, interleavedV6First[2])

        val interleavedV4First = LoopbackHttpProxy.orderDualStackAddresses(arrayOf(v4a, v4b, v6a))
        assertEq("v4-first[0]", v4a, interleavedV4First[0])
        assertEq("v4-first[1] falls back to v6", v6a, interleavedV4First[1])
        assertEq("v4-first[2] second v4", v4b, interleavedV4First[2])

        // 2. Dual-stack IPv6 -> IPv4 fallback succeeds when IPv6 fails to connect
        val attempted = ArrayList<InetAddress>()
        val sentinelSock = Socket()
        val connected = LoopbackHttpProxy.connectUpstream(
            arrayOf(v6a, v4a),
            443,
            5000,
            false,
            object : LoopbackHttpProxy.SocketConnector {
                override fun connect(addr: InetAddress, port: Int, connectTimeoutMs: Int, readTimeoutMs: Int): Socket {
                    attempted.add(addr)
                    assertTrue("positive connect timeout", connectTimeoutMs in 1..15_000)
                    if (addr == v6a) {
                        throw IOException("ENETUNREACH")
                    }
                    return sentinelSock
                }
            },
        )
        assertTrue("fallback returned connected socket", connected === sentinelSock)
        assertEq("attempted both v6 then v4", 2, attempted.size)
        assertEq("first attempt was IPv6", v6a, attempted[0])
        assertEq("second attempt was IPv4 fallback", v4a, attempted[1])

        // 3. SSRF MUST still be blocked if ANY resolved or fallback address is private/loopback/metadata
        val mixedBlockedLists = arrayOf(
            arrayOf(v6a, InetAddress.getByName("127.0.0.1")),
            arrayOf(v4a, InetAddress.getByName("::1")),
            arrayOf(v6a, InetAddress.getByName("10.0.0.1")),
            arrayOf(v4a, InetAddress.getByName("169.254.169.254")),
            arrayOf(v4a, InetAddress.getByName("::ffff:127.0.0.1")),
            arrayOf(v6a, InetAddress.getByName("fc00::1")),
        )
        for (mixed in mixedBlockedLists) {
            val dialCalls = intArrayOf(0)
            var threwForbidden = false
            try {
                LoopbackHttpProxy.connectUpstream(
                    mixed,
                    443,
                    5000,
                    false,
                    object : LoopbackHttpProxy.SocketConnector {
                        override fun connect(
                            addr: InetAddress,
                            port: Int,
                            connectTimeoutMs: Int,
                            readTimeoutMs: Int,
                        ): Socket {
                            dialCalls[0]++
                            return Socket()
                        }
                    },
                )
            } catch (_: LoopbackHttpProxy.ForbiddenTargetException) {
                threwForbidden = true
            }
            assertTrue("SSRF blocked mixed list ending with ${mixed[1]}", threwForbidden)
            assertEq("SSRF blocked before any dial for ${mixed[1]}", 0, dialCalls[0])
        }

        // 4. Real loopback dual-stack socket fallback: server bound strictly to 127.0.0.1;
        //    passing [::1, 127.0.0.1] fails on ::1 and falls back cleanly to 127.0.0.1!
        val acceptPool = Executors.newSingleThreadExecutor()
        try {
            ServerSocket(0, 4, InetAddress.getByName("127.0.0.1")).use { ipv4OnlyServer ->
                val port = ipv4OnlyServer.localPort
                val acceptFut = acceptPool.submit {
                    try {
                        ipv4OnlyServer.accept().use { s ->
                            s.getOutputStream().write(0x42)
                            s.getOutputStream().flush()
                        }
                    } catch (_: IOException) {
                    }
                }
                LoopbackHttpProxy.connectUpstream(
                    arrayOf(InetAddress.getByName("::1"), InetAddress.getByName("127.0.0.1")),
                    port,
                    3000,
                    true,
                ).use { live ->
                    assertEq("fallback connected to IPv4 loopback", InetAddress.getByName("127.0.0.1"), live.inetAddress)
                    assertEq("read timeout applied on fallback socket", 3000, live.soTimeout)
                    assertEq("fallback socket received upstream byte", 0x42, live.getInputStream().read())
                }
                acceptFut.get(3, TimeUnit.SECONDS)
            }
        } finally {
            acceptPool.shutdownNow()
        }
    }

    @Throws(Exception::class)
    private fun testConcurrentConnectTunnelsDoNotStarveGatewayPool() {
        val tunnelCount = 8 // Must exceed SystemGatewayServer corePoolSize (4)
        val acceptPool = SystemGatewayServer.createBoundedExecutor()
        val pumpPool = SystemGatewayServer.createTunnelPumpExecutor()
        val upstreamPool = Executors.newCachedThreadPool()
        try {
            ServerSocket(0, 16, InetAddress.getByName("127.0.0.1")).use { upstreamServer ->
                ServerSocket(0, 16, InetAddress.getByName("127.0.0.1")).use { proxyServer ->
                    val upstreamPort = upstreamServer.localPort
                    val proxyPort = proxyServer.localPort
                    val allTunnelsOpen = CountDownLatch(tunnelCount)

                    val upstreamAcceptor = Thread(
                        {
                            for (i in 0 until tunnelCount) {
                                try {
                                    val us = upstreamServer.accept()
                                    upstreamPool.submit {
                                        try {
                                            us.use { s ->
                                                s.getInputStream().use { input ->
                                                    s.getOutputStream().use { out ->
                                                        s.soTimeout = 5000
                                                        val line = readLineAscii(input)
                                                        out.write("ACK:$line\n".toByteArray(StandardCharsets.UTF_8))
                                                        out.flush()
                                                    }
                                                }
                                            }
                                        } catch (_: IOException) {
                                        }
                                    }
                                } catch (_: IOException) {
                                    break
                                }
                            }
                        },
                        "TestUpstreamAccept",
                    ).apply {
                        isDaemon = true
                        start()
                    }

                    val proxyAcceptor = Thread(
                        {
                            for (i in 0 until tunnelCount) {
                                try {
                                    val cs = proxyServer.accept()
                                    acceptPool.submit {
                                        try {
                                            cs.use { s ->
                                                s.getInputStream().use { input ->
                                                    s.getOutputStream().use { out ->
                                                        val req = readLineAscii(input)
                                                        val parts = req?.split(' ') ?: emptyList()
                                                        while (true) {
                                                            val hdr = readLineAscii(input)
                                                            if (hdr == null || hdr.isEmpty()) break
                                                        }
                                                        LoopbackHttpProxy.handleConnect(
                                                            if (parts.size >= 2) parts[1] else "",
                                                            null,
                                                            s,
                                                            input,
                                                            out,
                                                            proxyPort,
                                                            pumpPool,
                                                            true,
                                                            null,
                                                        )
                                                    }
                                                }
                                            }
                                        } catch (_: IOException) {
                                        }
                                    }
                                } catch (_: IOException) {
                                    break
                                }
                            }
                        },
                        "TestProxyAccept",
                    ).apply {
                        isDaemon = true
                        start()
                    }

                    val clients = ArrayList<Socket>()
                    try {
                        for (i in 0 until tunnelCount) {
                            val c = Socket(InetAddress.getByName("127.0.0.1"), proxyPort)
                            c.soTimeout = 5000
                            val cOut = c.getOutputStream()
                            val cIn = c.getInputStream()
                            cOut.write(
                                ("CONNECT 127.0.0.1:$upstreamPort HTTP/1.1\r\nHost: 127.0.0.1:$upstreamPort\r\n\r\n")
                                    .toByteArray(StandardCharsets.US_ASCII),
                            )
                            cOut.flush()
                            assertEq(
                                "concurrent tunnel #$i 200",
                                "HTTP/1.1 200 Connection Established",
                                readLineAscii(cIn),
                            )
                            assertEq("concurrent tunnel #$i blank", "", readLineAscii(cIn))
                            clients.add(c)
                            allTunnelsOpen.countDown()
                        }
                        assertTrue("all 8 tunnels open simultaneously", allTunnelsOpen.await(5, TimeUnit.SECONDS))
                        // Hold all 8 open simultaneously, then verify every single one pumps data!
                        for (i in 0 until tunnelCount) {
                            val c = clients[i]
                            val cOut = c.getOutputStream()
                            val cIn = c.getInputStream()
                            cOut.write("PING-$i\n".toByteArray(StandardCharsets.UTF_8))
                            cOut.flush()
                            assertEq("concurrent tunnel #$i echo", "ACK:PING-$i", readLineAscii(cIn))
                        }
                    } finally {
                        for (c in clients) {
                            try {
                                c.close()
                            } catch (_: IOException) {
                            }
                        }
                        upstreamAcceptor.interrupt()
                        proxyAcceptor.interrupt()
                    }
                }
            }
        } finally {
            acceptPool.shutdownNow()
            pumpPool.shutdownNow()
            upstreamPool.shutdownNow()
        }
    }

    @Test
    fun runSuite() {
        passed = 0
        testInvalidConnectTargetsReturn400()
        testInvalidForwardUrlsReturn400()
        testSelfLoopPreventionReturns403()
        testPrivateAndLoopbackSsrfBlocked403()
        testConnectBadGateway502()
        testConnectExecutorRejectionSendsClean502()
        testConnectTunnelRoundTrip()
        testHttpForwardProxy()
        testTcpKeepAliveAndConnectTunnelSocketTuning()
        testDualStackFallbackAndSsrfOnEveryAddress()
        testConcurrentConnectTunnelsDoNotStarveGatewayPool()
        println("LoopbackHttpProxyTest: ALL $passed ASSERTIONS PASSED")
    }

    companion object {
        @JvmStatic
        fun main(args: Array<String>) {
            LoopbackHttpProxyTest().runSuite()
        }
    }
}

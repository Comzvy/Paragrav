package com.paragrav.ai

import org.junit.Test
import java.io.File
import java.nio.charset.StandardCharsets
import java.nio.file.Files
import java.nio.file.LinkOption
import java.nio.file.Path
import java.util.Comparator
import java.util.HashMap

/**
 * Pure-JVM unit tests for [GoByokSidecar] binary resolution, strict loopback command building,
 * startup JSON parsing, and `/health` response validation.
 */
class GoByokSidecarTest {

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

    private fun deleteTree(root: Path?) {
        if (root == null || !Files.exists(root, LinkOption.NOFOLLOW_LINKS)) return
        Files.walk(root).use { stream ->
            stream.sorted(Comparator.reverseOrder()).forEach { p ->
                try {
                    Files.deleteIfExists(p)
                } catch (_: Throwable) {
                }
            }
        }
    }

    private fun testResolveBinaryAndBuildCommand() {
        val root = Files.createTempDirectory("agy-go-byok-sidecar-test-")
        try {
            val prefix = root.toFile()
            val bin = File(prefix, "bin")
            assertTrue("mkdir bin", bin.mkdirs())

            assertEq("missing binaries -> null", null, GoByokSidecar.resolveBinary(prefix))

            val standalone = File(bin, "agy-byok-proxy")
            Files.write(standalone.toPath(), byteArrayOf(0x7f, 'E'.code.toByte(), 'L'.code.toByte(), 'F'.code.toByte()))
            standalone.setExecutable(true, false)
            val r1 = GoByokSidecar.resolveBinary(prefix)
            assertTrue("standalone resolved", r1 != null && !r1.second && r1.first == standalone)

            val agySvc = File(bin, "agy-svc")
            Files.write(agySvc.toPath(), byteArrayOf(0x7f, 'E'.code.toByte(), 'L'.code.toByte(), 'F'.code.toByte()))
            agySvc.setExecutable(true, false)
            val r2 = GoByokSidecar.resolveBinary(prefix)
            assertTrue("agy-svc preferred over standalone", r2 != null && r2.second && r2.first == agySvc)

            val cfg = File(prefix, "config.json")
            val pid = File(prefix, "proxy.pid")
            val cmdMulti = GoByokSidecar.buildCommand(agySvc, true, 0, cfg, pid, "https://daily-cloudcode-pa.googleapis.com")
            assertEq("multicall subcommand", "byok", cmdMulti[1])
            assertTrue("strict loopback host", cmdMulti.contains("--host") && cmdMulti.contains("127.0.0.1"))
            assertTrue("port flag", cmdMulti.contains("--port") && cmdMulti.contains("0"))
            assertTrue("upstream flag", cmdMulti.contains("--upstream"))

            val cmdStandalone = GoByokSidecar.buildCommand(standalone, false, 45269, cfg, pid, null)
            assertEq("standalone skips byok subcommand", "--host", cmdStandalone[1])
            assertFalse("no upstream flag when null", cmdStandalone.contains("--upstream"))
            val token = GoByokSidecar.generateAuthToken()
            assertEq("auth token length", 64, token.length)
            assertFalse("command never carries the sidecar token", cmdMulti.contains(token) || cmdStandalone.contains(token))
            val env = HashMap<String, String>()
            GoByokSidecar.applyAuthToken(env, token)
            assertEq("token passed by environment", token, env[GoByokSidecar.AUTH_TOKEN_ENV])

            val reqObj = org.json.JSONObject().put("model", "old").put("request", org.json.JSONObject().put("k", "v"))
            val built = org.json.JSONObject(GoByokSidecar.buildInferenceRequestBody("agy-byok::auto::m1", reqObj))
            assertEq("built body pins model", "agy-byok::auto::m1", built.getString("model"))
            assertEq("original req not mutated", "old", reqObj.getString("model"))
        } finally {
            deleteTree(root)
        }
    }

    private fun testStartupAndHealthParsing() {
        val valid = """{"ok":true,"service":"remote","pid":42,"port":45269,"cloudCodeUrl":"http://127.0.0.1:45269/cloudcode","healthUrl":"http://127.0.0.1:45269/health"}"""
        val parsedInfo = GoByokSidecar.parseStartupLine(valid)
        assertTrue("valid startup parsed", parsedInfo != null)
        assertEq("startup port", 45269, parsedInfo?.port)
        assertEq("startup pid", 42, parsedInfo?.pid)

        val nonLoopback = """{"ok":true,"service":"remote","pid":42,"port":45269,"cloudCodeUrl":"http://0.0.0.0:45269/cloudcode","healthUrl":"http://0.0.0.0:45269/health"}"""
        assertEq("reject non-loopback startup URL", null, GoByokSidecar.parseStartupLine(nonLoopback))
        assertEq("reject blank line", null, GoByokSidecar.parseStartupLine(""))
        assertEq("reject malformed JSON", null, GoByokSidecar.parseStartupLine("{bad"))

        assertTrue("healthy 200 ok:true", GoByokSidecar.isHealthyResponse(200, """{"ok":true}"""))
        assertFalse("unhealthy 200 ok:false", GoByokSidecar.isHealthyResponse(200, """{"ok":false}"""))
        assertFalse("unhealthy 500 ok:true", GoByokSidecar.isHealthyResponse(500, """{"ok":true}"""))
        assertFalse("unhealthy empty", GoByokSidecar.isHealthyResponse(200, ""))

        val info = GoByokSidecar.StartupInfo(
            ok = true,
            service = "agy-remote-byok-proxy",
            pid = 42,
            port = 45269,
            cloudCodeUrl = "http://127.0.0.1:45269/cloudcode",
            healthUrl = "http://127.0.0.1:45269/health"
        )
        assertEq(
            "streaming inference URL",
            "http://127.0.0.1:45269/cloudcode/v1internal:streamGenerateContent?alt=sse",
            GoByokSidecar.buildInferenceUrl(info, true)
        )
        assertEq(
            "non-streaming inference URL",
            "http://127.0.0.1:45269/cloudcode/v1internal:generateContent",
            GoByokSidecar.buildInferenceUrl(info, false)
        )

        val req = org.json.JSONObject()
        req.put("model", "MODEL_PLACEHOLDER_M1500")
        req.put("request", org.json.JSONObject().put("contents", org.json.JSONArray()))
        val body = GoByokSidecar.buildInferenceRequestBody("agy-byok::auto::gpt-4.1", req)
        val parsed = org.json.JSONObject(body)
        assertEq("payload model override", "agy-byok::auto::gpt-4.1", parsed.getString("model"))
        assertTrue("payload preserves request", parsed.has("request"))
        assertEq("caller JSONObject not mutated", "MODEL_PLACEHOLDER_M1500", req.getString("model"))
    }

    private fun testConfigAndPidFileSync() {
        val root = Files.createTempDirectory("agy-go-byok-sidecar-cfg-")
        try {
            val filesDir = root.toFile()
            val cfgFile = GoByokSidecar.sidecarConfigFile(filesDir)
            val pidFile = GoByokSidecar.sidecarPidFile(filesDir)
            assertEq("runtime config path", File(File(filesDir, "runtime"), "byok-sidecar-config.json"), cfgFile)
            assertEq("runtime pid path", File(File(filesDir, "runtime"), "byok-sidecar.pid"), pidFile)

            val firstJson = """{"schemaVersion":2,"enabled":true,"activeProvider":"openai"}"""
            val written1 = GoByokSidecar.syncConfigFile(filesDir, firstJson)
            assertEq("syncConfigFile returns target", cfgFile, written1)
            assertTrue("config file exists", cfgFile.isFile)
            assertEq("config content matches", firstJson, cfgFile.readText(StandardCharsets.UTF_8))
            val leftoverTmp = File(cfgFile.parentFile, cfgFile.name + ".tmp")
            assertFalse("no temp file leftover", leftoverTmp.exists())

            val secondJson = """{"schemaVersion":2,"enabled":true,"activeProvider":"anthropic"}"""
            val written2 = GoByokSidecar.syncConfigFile(filesDir, secondJson)
            assertEq("second sync returns target", cfgFile, written2)
            assertEq("overwritten config matches", secondJson, cfgFile.readText(StandardCharsets.UTF_8))
            assertFalse("no temp leftover after overwrite", leftoverTmp.exists())
        } finally {
            deleteTree(root)
        }
    }

    private fun testEnvironmentSetup() {
        val root = Files.createTempDirectory("agy-go-byok-sidecar-env-")
        try {
            val filesDir = root.toFile()
            val prefix = File(filesDir, "usr")
            val tlsCert = File(File(File(prefix, "etc"), "tls"), "cert.pem")
            assertTrue("mkdir tls", tlsCert.parentFile.mkdirs())
            Files.write(tlsCert.toPath(), "DUMMY-TLS-CERT".toByteArray(StandardCharsets.UTF_8))

            // Falls back to $PREFIX/etc/tls/cert.pem when runtime cert is absent.
            val env1 = HashMap<String, String>()
            env1["LD_PRELOAD"] = "/fake/liblse_compat.so"
            GoByokSidecar.applyEnvironment(env1, prefix, filesDir)
            assertEq("HOME set", filesDir.absolutePath, env1["HOME"])
            assertEq("PREFIX set", prefix.absolutePath, env1["PREFIX"])
            assertEq("SSL_CERT_FILE falls back to prefix cert", tlsCert.absolutePath, env1["SSL_CERT_FILE"])
            assertEq("GODEBUG sets netdns=go", "netdns=go", env1["GODEBUG"])
            assertFalse("LD_PRELOAD removed", env1.containsKey("LD_PRELOAD"))

            // Prefers $filesDir/runtime/certs/ca-certificates.crt when present.
            val runtimeCert = File(File(File(filesDir, "runtime"), "certs"), "ca-certificates.crt")
            assertTrue("mkdir runtime certs", runtimeCert.parentFile.mkdirs())
            Files.write(runtimeCert.toPath(), "DUMMY-RUNTIME-CERT".toByteArray(StandardCharsets.UTF_8))

            val env2 = HashMap<String, String>()
            env2["GODEBUG"] = "madvdontneed=1"
            GoByokSidecar.applyEnvironment(env2, prefix, filesDir)
            assertEq("SSL_CERT_FILE prefers runtime cert", runtimeCert.absolutePath, env2["SSL_CERT_FILE"])
            assertEq("GODEBUG appends netdns=go", "madvdontneed=1,netdns=go", env2["GODEBUG"])

            // Preserves explicit overrides.
            val env3 = HashMap<String, String>()
            env3["SSL_CERT_FILE"] = "/custom/ca.pem"
            env3["GODEBUG"] = "netdns=go,http2debug=1"
            GoByokSidecar.applyEnvironment(env3, prefix, filesDir)
            assertEq("explicit SSL_CERT_FILE preserved", "/custom/ca.pem", env3["SSL_CERT_FILE"])
            assertEq("GODEBUG not duplicated", "netdns=go,http2debug=1", env3["GODEBUG"])
        } finally {
            deleteTree(root)
        }
    }

    @Test
    fun runSuite() {
        passed = 0
        testResolveBinaryAndBuildCommand()
        testStartupAndHealthParsing()
        testConfigAndPidFileSync()
        testEnvironmentSetup()
        println("GoByokSidecarTest: ALL $passed ASSERTIONS PASSED")
    }

    companion object {
        @JvmStatic
        fun main(args: Array<String>) {
            GoByokSidecarTest().runSuite()
        }
    }
}

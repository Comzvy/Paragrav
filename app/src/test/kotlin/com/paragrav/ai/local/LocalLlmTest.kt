package com.paragrav.ai.local

import android.webkit.JavascriptInterface
import com.paragrav.ai.AiProfileHealth
import com.paragrav.ai.AiProfileStore
import com.paragrav.bridge.AndroidBridge
import com.paragrav.bridge.ThemeBridge
import org.json.JSONArray
import org.json.JSONObject
import org.junit.Test
import java.io.BufferedReader
import java.io.ByteArrayInputStream
import java.io.File
import java.io.FileOutputStream
import java.io.IOException
import java.io.InputStreamReader
import java.net.InetAddress
import java.net.ServerSocket
import java.nio.charset.StandardCharsets
import java.nio.file.Files
import java.nio.file.attribute.PosixFilePermission
import java.util.Locale
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicReference

/**
 * Pure-JVM unit tests for [HuggingFaceCatalog], [LocalModelStore], and [LocalLlmManager].
 */
class LocalLlmTest {

    private var passed = 0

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

    private fun assertEquals(label: String, expected: Any?, actual: Any?) {
        if (if (expected == null) actual != null else expected != actual) {
            throw AssertionError("$label: expected <$expected> but got <$actual>")
        }
        passed++
    }

    private fun assertThrows(label: String, block: () -> Unit) {
        var threw = false
        try {
            block()
        } catch (_: IllegalArgumentException) {
            threw = true
        }
        assertTrue(label, threw)
    }

    @Throws(IOException::class)
    private fun createTempDir(prefix: String): File {
        val dir = Files.createTempDirectory(prefix).toFile()
        dir.deleteOnExit()
        return dir
    }

    private fun deleteRecursive(f: File?) {
        if (f == null || !f.exists()) return
        if (f.isDirectory) {
            f.listFiles()?.forEach { deleteRecursive(it) }
        }
        f.delete()
    }

    private fun testCatalogAndValidation() {
        val catalog = HuggingFaceCatalog.getCuratedCatalog()
        assertEquals("curated catalog size (5 LiteRT-LM NPU + 7 GGUF)", 12, catalog.size)
        assertEquals("curated LiteRT-LM count", 5, catalog.count { it.format.isLiteRt })
        assertEquals("curated GGUF count", 7, catalog.count { it.format == LocalModelFormat.GGUF })

        val qwen4b = HuggingFaceCatalog.findCuratedByRepo("unsloth/Qwen3-4B-GGUF")
        assertTrue("Qwen3-4B curated present", qwen4b != null)
        assertTrue("Qwen3-4B recommended", qwen4b!!.recommended)
        assertTrue("Qwen3-4B thinking", qwen4b.thinking)
        assertFalse("Qwen3-4B vision", qwen4b.vision)

        assertTrue("valid repoId", HuggingFaceCatalog.validateRepoId("unsloth/Qwen3-4B-GGUF"))
        assertFalse("traversal repoId", HuggingFaceCatalog.validateRepoId("../evil/repo"))
        assertFalse("empty repoId", HuggingFaceCatalog.validateRepoId(""))
        assertFalse("no slash repoId", HuggingFaceCatalog.validateRepoId("single-name"))

        assertTrue("valid gguf filename", HuggingFaceCatalog.validateGgufFilename("Qwen3-4B-Q4_K_M.gguf"))
        assertFalse("traversal filename", HuggingFaceCatalog.validateGgufFilename("../Qwen3.gguf"))
        assertFalse("slash filename", HuggingFaceCatalog.validateGgufFilename("dir/Qwen3.gguf"))
        assertFalse("non-gguf filename", HuggingFaceCatalog.validateGgufFilename("model.safetensors"))

        assertEquals("quant Q4_K_M", "Q4_K_M", HuggingFaceCatalog.extractQuantizationTag("Qwen3-4B-Q4_K_M.gguf"))
        assertEquals("quant IQ4_XS", "IQ4_XS", HuggingFaceCatalog.extractQuantizationTag("Model-IQ4_XS.gguf"))
        assertEquals("quant F16", "F16", HuggingFaceCatalog.extractQuantizationTag("model-f16.gguf"))

        val dlUrl = HuggingFaceCatalog.buildDownloadUrl("unsloth/Qwen3-4B-GGUF", "Qwen3-4B-Q4_K_M.gguf")
        assertEquals(
            "download URL",
            "https://huggingface.co/unsloth/Qwen3-4B-GGUF/resolve/main/Qwen3-4B-Q4_K_M.gguf?download=true",
            dlUrl
        )

        assertTrue("allow huggingface.co", HuggingFaceCatalog.isAllowedDownloadRedirectUrl("https://huggingface.co/unsloth/Qwen3-4B-GGUF/resolve/main/Qwen3-4B-Q4_K_M.gguf"))
        assertTrue("allow cas-bridge.xethub.hf.co", HuggingFaceCatalog.isAllowedDownloadRedirectUrl("https://cas-bridge.xethub.hf.co/xet-bridge-us/abc/file?token=xyz"))
        assertTrue("allow cloudfront", HuggingFaceCatalog.isAllowedDownloadRedirectUrl("https://d12345.cloudfront.net/path/file.gguf"))
        assertFalse("reject http", HuggingFaceCatalog.isAllowedDownloadRedirectUrl("http://huggingface.co/a/b.gguf"))
        assertFalse("reject localhost", HuggingFaceCatalog.isAllowedDownloadRedirectUrl("https://localhost/a/b.gguf"))
        assertFalse("reject loopback ipv4", HuggingFaceCatalog.isAllowedDownloadRedirectUrl("https://127.0.0.1/a/b.gguf"))
        assertFalse("reject private ipv4", HuggingFaceCatalog.isAllowedDownloadRedirectUrl("https://192.168.1.10/a/b.gguf"))
        assertFalse("reject userinfo", HuggingFaceCatalog.isAllowedDownloadRedirectUrl("https://user:pass@huggingface.co/a/b.gguf"))
        assertFalse("reject non-allowlisted host", HuggingFaceCatalog.isAllowedDownloadRedirectUrl("https://evil.example.com/a/b.gguf"))

        val compatOk = HuggingFaceCatalog.computeCompatibility(1110L * 1024 * 1024, 12288, 9000, 30000)
        assertEquals("compat ok", "compatible", compatOk.optString("level"))
        assertTrue("storage ok", compatOk.optBoolean("storageOk"))

        val compatTight = HuggingFaceCatalog.computeCompatibility(2500L * 1024 * 1024, 6144, 3000, 20000)
        assertEquals("compat tight", "tight", compatTight.optString("level"))

        val compatLargeRam = HuggingFaceCatalog.computeCompatibility(5030L * 1024 * 1024, 6144, 4000, 50000)
        assertEquals("compat too_large ram", "too_large", compatLargeRam.optString("level"))

        val compatLargeStorage = HuggingFaceCatalog.computeCompatibility(2500L * 1024 * 1024, 12288, 9000, 1000)
        assertEquals("compat too_large storage", "too_large", compatLargeStorage.optString("level"))
        assertFalse("storageOk false", compatLargeStorage.optBoolean("storageOk"))

        val qwen4bPixel = qwen4b.toJson(7573, 2150, 30000)
        val qwen4bCompat = qwen4bPixel.optJSONObject("compatibility")
        assertTrue("Qwen3-4B compat present", qwen4bCompat != null)
        assertEquals("Qwen3-4B on 2150MB avail is too_large", "too_large", qwen4bCompat!!.optString("level"))
        assertFalse("Qwen3-4B JSON recommended=false when too_large", qwen4bPixel.optBoolean("recommended", true))
        assertTrue("compatibility includes kvCacheMb", qwen4bCompat.optLong("kvCacheMb", 0L) > 300L)

        val qwen17b = HuggingFaceCatalog.findCuratedByRepo("unsloth/Qwen3-1.7B-GGUF")
        assertTrue("Qwen3-1.7B curated present", qwen17b != null)
        val qwen17bPixel = qwen17b!!.toJson(7573, 2150, 30000)
        val qwen17bCompat = qwen17bPixel.optJSONObject("compatibility")
        assertTrue("Qwen3-1.7B compat present", qwen17bCompat != null)
        assertEquals("Qwen3-1.7B on 2150MB avail is compatible", "compatible", qwen17bCompat!!.optString("level"))
    }

    @Throws(Exception::class)
    private fun testGgufMagicAndModelSlug() {
        val dir = createTempDir("local-llm-magic-")
        try {
            val valid = File(dir, "valid.gguf")
            FileOutputStream(valid).use { fos ->
                fos.write(byteArrayOf('G'.code.toByte(), 'G'.code.toByte(), 'U'.code.toByte(), 'F'.code.toByte(), 3, 0, 0, 0))
            }
            assertTrue("valid GGUF magic", LocalModelStore.isValidGgufHeader(valid))

            val bad = File(dir, "bad.gguf")
            FileOutputStream(bad).use { fos ->
                fos.write("HTML<!".toByteArray(StandardCharsets.US_ASCII))
            }
            assertFalse("invalid GGUF magic", LocalModelStore.isValidGgufHeader(bad))

            val tooShort = File(dir, "short.gguf")
            FileOutputStream(tooShort).use { fos ->
                fos.write("GGU".toByteArray(StandardCharsets.US_ASCII))
            }
            assertFalse("short GGUF file", LocalModelStore.isValidGgufHeader(tooShort))

            val slug = LocalModelStore.makeLocalModelId("unsloth/Qwen3-4B-GGUF", "Qwen3-4B-Q4_K_M.gguf")
            assertTrue("safe slug", LocalModelStore.isSafeModelId(slug))
            assertFalse("slug no slash", slug.contains("/"))
            assertThrows("reject traversal repoId in slug") {
                LocalModelStore.makeLocalModelId("../a/b", "m.gguf")
            }
            assertThrows("reject traversal filename in slug") {
                LocalModelStore.makeLocalModelId("a/b", "../m.gguf")
            }
        } finally {
            deleteRecursive(dir)
        }
    }

    @Throws(Exception::class)
    private fun testConfigPermissionsAndTokenRedaction() {
        val filesDir = createTempDir("local-llm-cfg-")
        try {
            val initial = LocalModelStore.loadConfig(filesDir, 8192)
            assertEquals("default port", 45272, initial.optInt("port"))
            assertEquals("default ctx 8GB", 8192, initial.optInt("contextSize"))
            assertEquals("default kv", "q8_0", initial.optString("kvCacheQuant"))
            assertEquals("default backend", "cpu", initial.optString("backend"))
            assertEquals("default liteRtBackend", "npu", initial.optString("liteRtBackend"))
            assertEquals("default idle", 300, initial.optInt("idleTimeoutSec"))
            assertTrue("default compactLocalPrompt", initial.optBoolean("compactLocalPrompt"))
            assertEquals("default maxLocalTools", 24, initial.optInt("maxLocalTools"))
            assertEquals("default reasoningBudget", 0, initial.optInt("reasoningBudget", -99))

            val largeRam = LocalModelStore.loadConfig(filesDir, 12288)
            assertEquals("default ctx 12GB", 16384, largeRam.optInt("contextSize"))

            val afterRb = LocalModelStore.updateSettings(filesDir, JSONObject().put("reasoningBudget", 512), 8192)
            assertEquals("reasoningBudget updated to 512", 512, afterRb.optInt("reasoningBudget"))
            assertEquals(
                "redacted settings exposes reasoningBudget",
                512,
                LocalModelStore.toRedactedSettingsJson(afterRb).optInt("reasoningBudget")
            )
            val rbUnlimited = LocalModelStore.updateSettings(filesDir, JSONObject().put("reasoningBudget", -1), 8192)
            assertEquals("reasoningBudget -1 unrestricted allowed", -1, rbUnlimited.optInt("reasoningBudget"))
            val rbReset = LocalModelStore.updateSettings(filesDir, JSONObject().put("reasoningBudget", 0), 8192)
            assertEquals("reasoningBudget reset to 0", 0, rbReset.optInt("reasoningBudget"))

            LocalModelStore.updateSettings(filesDir, JSONObject().put("hfToken", "hf_secret_12345"), 8192)

            val cfgFile = LocalModelStore.getConfigFile(filesDir)
            assertTrue("config file exists", cfgFile.isFile)
            try {
                val perms = Files.getPosixFilePermissions(cfgFile.toPath())
                assertFalse("not group readable", perms.contains(PosixFilePermission.GROUP_READ))
                assertFalse("not others readable", perms.contains(PosixFilePermission.OTHERS_READ))
                assertTrue("owner readable", perms.contains(PosixFilePermission.OWNER_READ))
                assertTrue("owner writable", perms.contains(PosixFilePermission.OWNER_WRITE))
            } catch (_: UnsupportedOperationException) {
            }

            val reloaded = LocalModelStore.loadConfig(filesDir, 8192)
            assertEquals("token persisted", "hf_secret_12345", reloaded.optString("hfToken"))

            val redacted = LocalModelStore.toRedactedSettingsJson(reloaded)
            assertTrue("hasHfToken true", redacted.optBoolean("hasHfToken"))
            assertFalse("hfToken key absent from redacted JSON", redacted.has("hfToken"))
            assertFalse("raw token absent from redacted string", redacted.toString().contains("hf_secret_12345"))

            val blankUpdate = JSONObject().put("hfToken", "   ").put("idleTimeoutSec", 600)
            val afterBlank = LocalModelStore.updateSettings(filesDir, blankUpdate, 8192)
            assertEquals("blank update preserves token", "hf_secret_12345", afterBlank.optString("hfToken"))
            assertEquals("other setting updated", 600, afterBlank.optInt("idleTimeoutSec"))

            val afterClear = LocalModelStore.updateSettings(filesDir, JSONObject().put("clearHfToken", true), 8192)
            assertEquals("token cleared", "", afterClear.optString("hfToken"))
            assertFalse("hasHfToken false after clear", LocalModelStore.toRedactedSettingsJson(afterClear).optBoolean("hasHfToken"))
        } finally {
            deleteRecursive(filesDir)
        }
    }

    @Throws(Exception::class)
    private fun testResumableDownloadLoopback() {
        val dir = createTempDir("local-llm-dl-")
        try {
            val fullPayload = "GGUF\u0003\u0000\u0000\u0000hello-local-model-bytes".toByteArray(StandardCharsets.UTF_8)
            val seenRange = AtomicReference("")
            val seenAuth = AtomicReference("")

            ServerSocket(0, 4, InetAddress.getByName("127.0.0.1")).use { server ->
                val port = server.localPort
                val t = Thread {
                    try {
                        server.accept().use { s ->
                            val br = BufferedReader(InputStreamReader(s.getInputStream(), StandardCharsets.UTF_8))
                            var startOffset = 0
                            while (true) {
                                val line = br.readLine()
                                if (line.isNullOrEmpty()) break
                                if (line.lowercase(Locale.US).startsWith("range:")) {
                                    seenRange.set(line)
                                    val v = line.substring(line.indexOf('=') + 1).replace("-", "").trim()
                                    startOffset = v.toInt()
                                } else if (line.lowercase(Locale.US).startsWith("authorization:")) {
                                    seenAuth.set(line)
                                }
                            }
                            val remaining = fullPayload.size - startOffset
                            val out = s.getOutputStream()
                            val header = "HTTP/1.1 206 Partial Content\r\nContent-Length: $remaining\r\nConnection: close\r\n\r\n"
                            out.write(header.toByteArray(StandardCharsets.UTF_8))
                            out.write(fullPayload, startOffset, remaining)
                            out.flush()
                        }
                    } catch (_: IOException) {
                    }
                }
                t.isDaemon = true
                t.start()

                val target = File(dir, "resumed.gguf")
                val part = File(target.absolutePath + ".part")
                FileOutputStream(part).use { it.write(fullPayload, 0, 8) }

                val size = LocalModelStore.downloadToFile(
                    "http://127.0.0.1:$port/model.gguf",
                    target,
                    "hf_test_tok",
                    AtomicBoolean(false),
                    LocalModelStore.RedirectValidator { url -> url.startsWith("http://127.0.0.1:") },
                    null
                )
                assertEquals("resumed size", fullPayload.size.toLong(), size)
                assertTrue("range header sent", seenRange.get().contains("bytes=8-"))
                assertTrue("auth header sent", seenAuth.get().contains("Bearer hf_test_tok"))
                assertTrue("target exists", target.isFile)
                assertFalse("part removed", part.exists())
                assertTrue("target has valid GGUF magic", LocalModelStore.isValidGgufHeader(target))
            }

            ServerSocket(0, 4, InetAddress.getByName("127.0.0.1")).use { server ->
                val port = server.localPort
                val t = Thread {
                    try {
                        server.accept().use { s ->
                            val br = BufferedReader(InputStreamReader(s.getInputStream(), StandardCharsets.UTF_8))
                            while (true) {
                                val line = br.readLine()
                                if (line.isNullOrEmpty()) break
                            }
                            val bad = "NOT_A_GGUF_FILE".toByteArray(StandardCharsets.UTF_8)
                            val out = s.getOutputStream()
                            out.write(("HTTP/1.1 200 OK\r\nContent-Length: ${bad.size}\r\nConnection: close\r\n\r\n").toByteArray(StandardCharsets.UTF_8))
                            out.write(bad)
                            out.flush()
                        }
                    } catch (_: IOException) {
                    }
                }
                t.isDaemon = true
                t.start()

                val target = File(dir, "corrupt.gguf")
                val part = File(target.absolutePath + ".part")
                var rejected = false
                try {
                    LocalModelStore.downloadToFile(
                        "http://127.0.0.1:$port/corrupt.gguf",
                        target,
                        "",
                        AtomicBoolean(false),
                        LocalModelStore.RedirectValidator { url -> url.startsWith("http://127.0.0.1:") },
                        null
                    )
                } catch (e: IOException) {
                    rejected = e.message != null && e.message!!.lowercase(Locale.US).contains("gguf")
                }
                assertTrue("corrupt GGUF rejected", rejected)
                assertFalse("corrupt target not created", target.exists())
                assertFalse("corrupt part cleaned up", part.exists())
            }

            ServerSocket(0, 4, InetAddress.getByName("127.0.0.1")).use { server ->
                val port = server.localPort
                val t = Thread {
                    try {
                        server.accept().use { s ->
                            val br = BufferedReader(InputStreamReader(s.getInputStream(), StandardCharsets.UTF_8))
                            while (true) {
                                val line = br.readLine()
                                if (line.isNullOrEmpty()) break
                            }
                            val out = s.getOutputStream()
                            out.write("HTTP/1.1 401 Unauthorized\r\nContent-Length: 0\r\nConnection: close\r\n\r\n".toByteArray(StandardCharsets.UTF_8))
                            out.flush()
                        }
                    } catch (_: IOException) {
                    }
                }
                t.isDaemon = true
                t.start()

                val target = File(dir, "gated.gguf")
                var gatedErr = false
                try {
                    LocalModelStore.downloadToFile(
                        "http://127.0.0.1:$port/gated.gguf",
                        target,
                        "",
                        AtomicBoolean(false),
                        LocalModelStore.RedirectValidator { url -> url.startsWith("http://127.0.0.1:") },
                        null
                    )
                } catch (e: IOException) {
                    gatedErr = e.message != null && e.message!!.lowercase(Locale.US).contains("gated")
                }
                assertTrue("401 produces clear gated message", gatedErr)
            }
        } finally {
            deleteRecursive(dir)
        }
    }

    @Throws(Exception::class)
    private fun testCommandBuilderIdleAndProfileSync() {
        val cpuCmd = LocalLlmManager.buildServerCommand(
            "/data/usr/bin/llama-server", 45272, "/data/local_models/m.gguf", "qwen3-4b",
            8192, 4, "q8_0", "cpu"
        )
        assertTrue("cpu host flag", cpuCmd.contains("--host") && cpuCmd.contains("127.0.0.1"))
        assertEquals("cpu single slot -np 1", "1", cpuCmd[cpuCmd.indexOf("-np") + 1])
        assertEquals("cpu batch cap -b 512", "512", cpuCmd[cpuCmd.indexOf("-b") + 1])
        assertEquals("cpu ubatch cap -ub 256", "256", cpuCmd[cpuCmd.indexOf("-ub") + 1])
        assertTrue("cpu jinja flag", cpuCmd.contains("--jinja"))
        assertTrue("cpu cache-reuse", cpuCmd.contains("--cache-reuse") && cpuCmd.contains("256"))
        assertTrue("cpu flash-attn auto", cpuCmd.contains("--flash-attn") && cpuCmd.contains("auto"))
        assertEquals("cpu ngl 0", "0", cpuCmd[cpuCmd.indexOf("-ngl") + 1])
        assertEquals("default reasoning-budget 0", "0", cpuCmd[cpuCmd.indexOf("--reasoning-budget") + 1])

        val gpuCmd = LocalLlmManager.buildServerCommand(
            "/data/usr/bin/llama-server", 45272, "/data/local_models/m.gguf", "qwen3-4b",
            8192, 4, "q8_0", "vulkan", 1024
        )
        assertEquals("vulkan ngl 99", "99", gpuCmd[gpuCmd.indexOf("-ngl") + 1])
        assertEquals("explicit reasoning-budget 1024", "1024", gpuCmd[gpuCmd.indexOf("--reasoning-budget") + 1])

        val unlimCmd = LocalLlmManager.buildServerCommand(
            "/data/usr/bin/llama-server", 45272, "/data/local_models/m.gguf", "qwen3-4b",
            8192, 4, "q8_0", "cpu", -1
        )
        assertEquals("unrestricted reasoning-budget -1", "-1", unlimCmd[unlimCmd.indexOf("--reasoning-budget") + 1])

        val now = 1_000_000L
        assertFalse("idle disabled when 0", LocalLlmManager.shouldUnloadForIdle(now, now - 500_000L, 0, 0))
        assertFalse("idle blocked by in-flight", LocalLlmManager.shouldUnloadForIdle(now, now - 500_000L, 300, 1))
        assertFalse("idle not elapsed", LocalLlmManager.shouldUnloadForIdle(now, now - 100_000L, 300, 0))
        assertTrue("idle elapsed triggers unload", LocalLlmManager.shouldUnloadForIdle(now, now - 301_000L, 300, 0))

        val existing = JSONObject().put("profiles", JSONArray().put(JSONObject().put("id", "other-prof").put("name", "Other")))
        val localCfg = JSONObject().put("port", 45272).put("compactLocalPrompt", true).put("maxLocalTools", 24)
        val downloaded = JSONArray().put(
            JSONObject().put("id", "unsloth-qwen3-4b").put("displayName", "Qwen3 4B")
                .put("supportsThinking", true).put("supportsImages", false)
        )

        val synced = LocalLlmManager.buildProfileConfig(existing, localCfg, downloaded, 8192)
        val profiles = synced.getJSONArray("profiles")
        assertEquals("other + local profiles", 2, profiles.length())
        val localProf = profiles.getJSONObject(1)
        assertEquals("local profile id", "local-huggingface", localProf.optString("id"))
        assertEquals("local profile baseUrl", "http://127.0.0.1:45272/v1", localProf.optString("baseUrl"))
        assertEquals("local profile wireProtocol", "openai", localProf.optString("wireProtocol"))
        assertTrue("local profile enabled", localProf.optBoolean("enabled"))
        assertTrue("managedLocalLlm flag", localProf.optBoolean("managedLocalLlm"))
        assertTrue("compactLocalPrompt flag", localProf.optBoolean("compactLocalPrompt"))
        assertEquals("maxLocalTools", 24, localProf.optInt("maxLocalTools"))
        val m0 = localProf.getJSONArray("models").getJSONObject(0)
        assertEquals("model modelId schema", "unsloth-qwen3-4b", m0.optString("modelId"))
        assertEquals("model displayName schema", "Qwen3 4B", m0.optString("displayName"))
        assertFalse("model legacy id absent", m0.has("id"))
        assertFalse("model legacy name absent", m0.has("name"))
        assertEquals("model maxTokens", 8192, m0.optInt("maxTokens"))
        assertEquals("model maxOutputTokens", 4096, m0.optInt("maxOutputTokens"))
        assertTrue("model supportsThinking", m0.optBoolean("supportsThinking"))
        assertFalse("model supportsImages", m0.optBoolean("supportsImages"))
        assertTrue("model supportedEfforts array present", m0.optJSONArray("supportedEfforts") != null)
        assertEquals("model supportedEfforts empty array", 0, m0.optJSONArray("supportedEfforts")!!.length())

        val cleared = LocalLlmManager.buildProfileConfig(synced, localCfg, JSONArray(), 8192)
        assertEquals("only other profile remains", 1, cleared.getJSONArray("profiles").length())
        assertEquals("other profile preserved", "other-prof", cleared.getJSONArray("profiles").getJSONObject(0).optString("id"))
    }

    @Throws(Exception::class)
    private fun testProfileRoundTripAndCatalogCompatibility() {
        val freshCfg = JSONObject().put("enabled", false).put("multiProviderMode", false).put("profiles", JSONArray())
        val localCfg = JSONObject().put("port", 45272).put("compactLocalPrompt", true).put("maxLocalTools", 18)
        val downloaded = JSONArray().put(
            JSONObject().put("id", "unsloth-qwen3-4b").put("displayName", "Qwen3 4B")
                .put("supportsThinking", true).put("supportsImages", false)
        )

        val built = LocalLlmManager.buildProfileConfig(freshCfg, localCfg, downloaded, 12288)
        assertTrue("fresh user gets enabled=true for local models", built.optBoolean("enabled", false))
        assertEquals("fresh user activeProfileId set to local-huggingface", LocalLlmManager.LOCAL_PROFILE_ID, built.optString("activeProfileId"))

        val rawLocalProf = built.getJSONArray("profiles").getJSONObject(0)
        assertEquals("managed local profile display name uses Local label", "Local (llama.cpp)", rawLocalProf.optString("name"))
        val normProf = AiProfileStore.normalizeProfileJson(rawLocalProf, JSONObject(), 0)
        assertTrue("normalizeProfileJson preserves managedLocalLlm", normProf.optBoolean("managedLocalLlm", false))
        assertTrue("normalizeProfileJson preserves compactLocalPrompt", normProf.optBoolean("compactLocalPrompt", false))
        assertEquals("normalizeProfileJson preserves maxLocalTools", 18, normProf.optInt("maxLocalTools", -1))

        val lowTools = JSONObject(rawLocalProf.toString()).put("maxLocalTools", 1)
        assertEquals("maxLocalTools lower clamp", AiProfileStore.MIN_LOCAL_TOOLS, AiProfileStore.normalizeProfileJson(lowTools, JSONObject(), 0).optInt("maxLocalTools", -1))
        val highTools = JSONObject(rawLocalProf.toString()).put("maxLocalTools", 999)
        assertEquals("maxLocalTools upper clamp", AiProfileStore.MAX_LOCAL_TOOLS, AiProfileStore.normalizeProfileJson(highTools, JSONObject(), 0).optInt("maxLocalTools", -1))

        val defaults = JSONObject().put("enabled", false).put("activeProvider", "gemini").put("providers", JSONObject())
        val normalized = AiProfileStore.migrateAndNormalizeConfig(defaults, built)
        assertTrue("normalized config remains enabled", normalized.optBoolean("enabled", false))
        assertEquals("normalized activeProfileId preserved", LocalLlmManager.LOCAL_PROFILE_ID, normalized.optString("activeProfileId"))

        val specs = AiProfileStore.extractSpecs(normalized)
        assertEquals("one extracted profile spec", 1, specs.size)
        val spec = specs[0]
        assertEquals("spec id", LocalLlmManager.LOCAL_PROFILE_ID, spec.id)
        assertTrue("spec isUsableProfile", AiProfileStore.isUsableProfile(spec))
        assertEquals("spec enabledModelIds count", 1, spec.enabledModelIds.size)
        assertEquals("spec enabledModelIds[0]", "unsloth-qwen3-4b", spec.enabledModelIds[0])
        assertTrue("spec thinkingModelIds contains model", spec.thinkingModelIds.contains("unsloth-qwen3-4b"))
        assertTrue("spec rawJson retains managedLocalLlm", spec.rawJson!!.optBoolean("managedLocalLlm", false))
        assertTrue("spec rawJson retains compactLocalPrompt", spec.rawJson.optBoolean("compactLocalPrompt", false))
        assertEquals("spec rawJson retains maxLocalTools", 18, spec.rawJson.optInt("maxLocalTools", -1))

        val m0 = spec.rawJson.getJSONArray("models").getJSONObject(0)
        assertEquals("catalog modelId present", "unsloth-qwen3-4b", m0.optString("modelId", ""))
        assertEquals("catalog displayName present", "Qwen3 4B", m0.optString("displayName", ""))
        assertTrue("catalog model enabled", m0.optBoolean("enabled", false))

        val cloudProfs = JSONArray().put(
            JSONObject()
                .put("id", "cloud-gemini")
                .put("name", "My Gemini")
                .put("providerId", "gemini")
                .put("apiKey", "AIzaFakeKey123")
                .put("baseUrl", "https://generativelanguage.googleapis.com")
                .put("wireProtocol", "genai")
                .put("enabled", true)
                .put("models", JSONArray().put(JSONObject().put("modelId", "gemini-2.5-flash").put("displayName", "Gemini 2.5 Flash").put("enabled", true)))
        )
        val cloudCfg = JSONObject()
            .put("enabled", true)
            .put("multiProviderMode", false)
            .put("activeProfileId", "cloud-gemini")
            .put("profiles", cloudProfs)

        val combined = LocalLlmManager.buildProfileConfig(cloudCfg, localCfg, downloaded, 8192)
        assertTrue("combined enables multiProviderMode", combined.optBoolean("multiProviderMode", false))
        assertEquals("combined keeps cloud activeProfileId", "cloud-gemini", combined.optString("activeProfileId"))
        assertEquals("combined has 2 profiles", 2, combined.getJSONArray("profiles").length())

        val afterDeleteOnly = LocalLlmManager.buildProfileConfig(built, localCfg, JSONArray(), 8192)
        assertEquals("no profiles left", 0, afterDeleteOnly.getJSONArray("profiles").length())
        assertFalse("enabled reset to false when only local profile removed", afterDeleteOnly.optBoolean("enabled", true))
        assertEquals("activeProfileId cleared", "", afterDeleteOnly.optString("activeProfileId"))
    }

    private fun testBeginEndRequestIdleProtection() {
        LocalLlmManager.resetInFlightForTest()
        assertEquals("initial in-flight 0", 0, LocalLlmManager.getInFlightRequestCount())

        LocalLlmManager.beginRequest()
        LocalLlmManager.beginRequest()
        assertEquals("two in-flight requests", 2, LocalLlmManager.getInFlightRequestCount())
        val fakeNow = System.currentTimeMillis() + 600_000L
        assertFalse(
            "idle unload blocked while 2 requests in flight",
            LocalLlmManager.shouldUnloadForIdle(fakeNow, fakeNow - 500_000L, 300, LocalLlmManager.getInFlightRequestCount())
        )

        LocalLlmManager.endRequest()
        assertEquals("one in-flight request remaining", 1, LocalLlmManager.getInFlightRequestCount())
        assertFalse(
            "idle unload still blocked while 1 request in flight",
            LocalLlmManager.shouldUnloadForIdle(fakeNow, fakeNow - 500_000L, 300, LocalLlmManager.getInFlightRequestCount())
        )

        LocalLlmManager.endRequest()
        assertEquals("zero in-flight requests", 0, LocalLlmManager.getInFlightRequestCount())
        assertTrue(
            "idle unload allowed once all requests ended and timeout elapsed",
            LocalLlmManager.shouldUnloadForIdle(fakeNow, fakeNow - 500_000L, 300, LocalLlmManager.getInFlightRequestCount())
        )

        LocalLlmManager.endRequest()
        assertEquals("in-flight floored at 0", 0, LocalLlmManager.getInFlightRequestCount())
    }

    @Throws(Exception::class)
    private fun testCorruptConfigAndHfTokenHardening() {
        val filesDir = createTempDir("local-llm-corrupt-")
        try {
            val cfgFile = LocalModelStore.getConfigFile(filesDir)
            val secret = "hf_super_secret_do_not_log_98765"
            FileOutputStream(cfgFile).use { it.write(("{\"hfToken\": \"$secret\", broken json").toByteArray(StandardCharsets.UTF_8)) }

            val capturedLog = AtomicReference("")
            LocalModelStore.testLogSink = LocalModelStore.LogSink { level, msg -> capturedLog.set("$level:$msg") }
            try {
                val recovered = LocalModelStore.loadConfig(filesDir, 8192)
                assertEquals("recovered default port", LocalModelStore.DEFAULT_PORT, recovered.optInt("port"))
                assertEquals("recovered empty hfToken", "", recovered.optString("hfToken"))
                assertTrue("warning was logged", capturedLog.get().isNotEmpty())
                assertFalse("logged warning does not leak hfToken", capturedLog.get().contains(secret))
            } finally {
                LocalModelStore.testLogSink = null
            }

            val scrubbed = LocalModelStore.redactSecret("Error near $secret at offset 12", secret, "fallback")
            assertFalse("scrubbed error does not contain secret", scrubbed.contains(secret))
            assertTrue("scrubbed error contains REDACTED", scrubbed.contains("[REDACTED]"))

            val afterBad = LocalModelStore.updateSettings(filesDir, JSONObject().put("hfToken", "hf_good\r\nX-Injected: 1"), 8192)
            assertEquals("CRLF hfToken rejected", "", afterBad.optString("hfToken"))
        } finally {
            deleteRecursive(filesDir)
        }
    }

    @Throws(Exception::class)
    private fun testHubRedirectValidationAndAuthStripping() {
        assertFalse("reject CR in redirect URL", HuggingFaceCatalog.isAllowedDownloadRedirectUrl("https://huggingface.co/a\rb"))
        assertFalse("reject LF in redirect URL", HuggingFaceCatalog.isAllowedDownloadRedirectUrl("https://huggingface.co/a\nb"))
        assertFalse("reject backslash in redirect URL", HuggingFaceCatalog.isAllowedDownloadRedirectUrl("https://huggingface.co\\@evil.com/a"))

        ServerSocket(0, 4, InetAddress.getByName("127.0.0.1")).use { serverA ->
            val portA = serverA.localPort
            val tA = Thread {
                try {
                    serverA.accept().use { s ->
                        val br = BufferedReader(InputStreamReader(s.getInputStream(), StandardCharsets.UTF_8))
                        while (true) {
                            val line = br.readLine()
                            if (line.isNullOrEmpty()) break
                        }
                        val out = s.getOutputStream()
                        out.write("HTTP/1.1 302 Found\r\nLocation: https://evil.example.com/steal\r\nContent-Length: 0\r\nConnection: close\r\n\r\n".toByteArray(StandardCharsets.UTF_8))
                        out.flush()
                    }
                } catch (_: IOException) {
                }
            }
            tA.isDaemon = true
            tA.start()

            var blocked = false
            try {
                HuggingFaceCatalog.fetchHubJson(
                    "http://127.0.0.1:$portA/api/models",
                    "hf_secret_hub_1",
                    HuggingFaceCatalog.RedirectValidator { url -> url.startsWith("http://127.0.0.1:") }
                )
            } catch (e: IOException) {
                blocked = e.message != null && e.message!!.lowercase(Locale.US).contains("blocked")
            }
            assertTrue("disallowed hub redirect blocked", blocked)
        }

        val hostAAuth = AtomicReference("")
        val hostBAuth = AtomicReference("")
        ServerSocket(0, 4, InetAddress.getByName("127.0.0.1")).use { serverA ->
            ServerSocket(0, 4, InetAddress.getByName("127.0.0.1")).use { serverB ->
                val portA = serverA.localPort
                val portB = serverB.localPort

                val tA = Thread {
                    try {
                        serverA.accept().use { s ->
                            val br = BufferedReader(InputStreamReader(s.getInputStream(), StandardCharsets.UTF_8))
                            while (true) {
                                val line = br.readLine()
                                if (line.isNullOrEmpty()) break
                                if (line.lowercase(Locale.US).startsWith("authorization:")) hostAAuth.set(line)
                            }
                            val out = s.getOutputStream()
                            val resp = "HTTP/1.1 302 Found\r\nLocation: http://localhost:$portB/final\r\nContent-Length: 0\r\nConnection: close\r\n\r\n"
                            out.write(resp.toByteArray(StandardCharsets.UTF_8))
                            out.flush()
                        }
                    } catch (_: IOException) {
                    }
                }
                val tB = Thread {
                    try {
                        serverB.accept().use { s ->
                            val br = BufferedReader(InputStreamReader(s.getInputStream(), StandardCharsets.UTF_8))
                            while (true) {
                                val line = br.readLine()
                                if (line.isNullOrEmpty()) break
                                if (line.lowercase(Locale.US).startsWith("authorization:")) hostBAuth.set(line)
                            }
                            val body = "{\"ok\":true}".toByteArray(StandardCharsets.UTF_8)
                            val out = s.getOutputStream()
                            out.write(("HTTP/1.1 200 OK\r\nContent-Length: ${body.size}\r\nConnection: close\r\n\r\n").toByteArray(StandardCharsets.UTF_8))
                            out.write(body)
                            out.flush()
                        }
                    } catch (_: IOException) {
                    }
                }
                tA.isDaemon = true
                tB.isDaemon = true
                tA.start()
                tB.start()

                val body = HuggingFaceCatalog.fetchHubJson(
                    "http://127.0.0.1:$portA/api/models",
                    "hf_secret_hub_token_xyz",
                    HuggingFaceCatalog.RedirectValidator { url ->
                        url.startsWith("http://127.0.0.1:") || url.startsWith("http://localhost:")
                    }
                )
                assertEquals("cross-host redirect body", "{\"ok\":true}", body)
                assertTrue("initial host received Bearer token", hostAAuth.get().contains("Bearer hf_secret_hub_token_xyz"))
                assertEquals("cross-host redirect stripped Authorization header", "", hostBAuth.get())
            }
        }
    }

    @Throws(Exception::class)
    private fun testPropsCapAndBridgeJsEscaping() {
        val validProps = "{\"default_generation_settings\":{\"n_ctx\":12288}}".toByteArray(StandardCharsets.UTF_8)
        assertEquals("valid props n_ctx parsed", 12288, LocalLlmManager.parseEffectiveContextFromStream(ByteArrayInputStream(validProps)))

        val oversized = ByteArray(300 * 1024) { ' '.code.toByte() }
        assertEquals("oversized props stream returns 0", 0, LocalLlmManager.parseEffectiveContextFromStream(ByteArrayInputStream(oversized)))

        val raw = "{\"msg\":\"a\u2028b\u2029</script>\"}"
        val escaped = AndroidBridge.escapeJsonForEvaluateJavascript(raw)
        assertFalse("U+2028 escaped", escaped.contains("\u2028"))
        assertFalse("U+2029 escaped", escaped.contains("\u2029"))
        assertFalse("</ escaped", escaped.contains("</"))
        assertTrue("contains \\u2028 sequence", escaped.contains("\\u2028"))
        assertTrue("contains \\u2029 sequence", escaped.contains("\\u2029"))
        assertTrue("contains <\\/ sequence", escaped.contains("<\\/"))
        assertEquals("null payload defaults to {}", "{}", AndroidBridge.escapeJsonForEvaluateJavascript(null))

        val m2 = AndroidBridge::class.java.getMethod("startLocalLlmServer", String::class.java, String::class.java)
        assertTrue("2-arg startLocalLlmServer has @JavascriptInterface", m2.isAnnotationPresent(JavascriptInterface::class.java))
        val m4 = AndroidBridge::class.java.getMethod(
            "startLocalLlmServerWithOptions",
            String::class.java, String::class.java, String::class.java, Int::class.javaPrimitiveType
        )
        assertTrue("4-arg startLocalLlmServerWithOptions has @JavascriptInterface", m4.isAnnotationPresent(JavascriptInterface::class.java))
        var legacyOverloadExists = false
        try {
            AndroidBridge::class.java.getMethod(
                "startLocalLlmServer",
                String::class.java, String::class.java, String::class.java, Int::class.javaPrimitiveType
            )
            legacyOverloadExists = true
        } catch (_: NoSuchMethodException) {
        }
        assertFalse("4-arg overloaded startLocalLlmServer eliminated", legacyOverloadExists)

        val ctor = AndroidBridge::class.java.getDeclaredConstructor(ThemeBridge::class.java)
        ctor.isAccessible = true
        val bridge = ctor.newInstance(*arrayOf<Any?>(null))
        val unauth = JSONObject(bridge.startLocalLlmServerWithOptions("bad-token", "m1", "cpu", 4096))
        assertFalse("unauth startLocalLlmServerWithOptions rejected", unauth.optBoolean("ok", true))
        val unauth2 = JSONObject(bridge.startLocalLlmServer("bad-token", "m1"))
        assertFalse("unauth 2-arg startLocalLlmServer rejected", unauth2.optBoolean("ok", true))
        val validToken = bridge.getBlobBridgeToken()
        val nullCtxBridge = JSONObject(bridge.startLocalLlmServerWithOptions(validToken, "m1", "cpu", 4096))
        assertFalse("valid token with null appContext fails safely", nullCtxBridge.optBoolean("ok", true))

        val unauthStop = JSONObject(bridge.stopLocalLlmServer("bad-token"))
        assertFalse("unauth stopLocalLlmServer rejected", unauthStop.optBoolean("ok", true))
        val okStop = JSONObject(bridge.stopLocalLlmServer(validToken))
        assertTrue("async stopLocalLlmServer returns ok=true", okStop.optBoolean("ok", false))
        assertTrue("async stopLocalLlmServer returns stopping=true", okStop.optBoolean("stopping", false))

        val unauthDel = JSONObject(bridge.deleteLocalLlmModel("bad-token", "m1"))
        assertFalse("unauth deleteLocalLlmModel rejected", unauthDel.optBoolean("ok", true))
        val nullCtxDel = JSONObject(bridge.deleteLocalLlmModel(validToken, "m1"))
        assertFalse("null ctx deleteLocalLlmModel fails safely", nullCtxDel.optBoolean("ok", true))

        val nullCtxRes = LocalLlmManager.startServerAsync(null, "m1", "cpu", 4096, null)
        assertFalse("null ctx startServerAsync returns ok=false", nullCtxRes.optBoolean("ok", true))
    }

    @Throws(Exception::class)
    private fun testPreflightRamGuardReuseAndProfileDurability() {
        val mb = 1024L * 1024L

        val kv8kQ8 = LocalLlmManager.estimateKvCacheMb(2382L * mb, 8192, "q8_0")
        val kv32kQ8 = LocalLlmManager.estimateKvCacheMb(2382L * mb, 32768, "q8_0")
        val kv8kQ4 = LocalLlmManager.estimateKvCacheMb(2382L * mb, 8192, "q4_0")
        val kv8kF16 = LocalLlmManager.estimateKvCacheMb(2382L * mb, 8192, "f16")
        assertTrue("32k KV > 8k KV", kv32kQ8 > kv8kQ8 * 3L)
        assertTrue("f16 KV > q8_0 KV > q4_0 KV", kv8kF16 > kv8kQ8 && kv8kQ8 > kv8kQ4)

        val clampRes = LocalLlmManager.evaluateMemoryPreflight(1057L * mb, 32768, "q8_0", 7573L, 2150L, 2048L)
        assertTrue("Qwen3-1.7B 32k auto-clamp succeeds", clampRes.ok)
        assertTrue("Qwen3-1.7B 32k was clamped", clampRes.clamped)
        assertTrue("clamped ctx < 32768 and >= 4096", clampRes.resolvedCtxSize in 4096..16384)
        assertTrue("clamped estimated RAM <= safeBudget", clampRes.estimatedRamMb <= clampRes.safeBudgetMb)
        assertTrue("clamp warning non-empty", clampRes.warning.isNotEmpty())

        val tightClampRes = LocalLlmManager.evaluateMemoryPreflight(1057L * mb, 32768, "q8_0", 7573L, 1750L, 1024L)
        assertTrue("Qwen3-1.7B tight auto-clamp succeeds", tightClampRes.ok)
        assertTrue("Qwen3-1.7B tight clamped <= 8192", tightClampRes.clamped && tightClampRes.resolvedCtxSize <= 8192)

        val oomRes = LocalLlmManager.evaluateMemoryPreflight(2382L * mb, 32768, "q8_0", 7573L, 2150L, 2048L)
        assertFalse("Qwen3-4B on 2150MB avail blocked before spawn", oomRes.ok)
        assertTrue("OOM error mentions RAM/LMK", oomRes.error.contains("RAM") && oomRes.error.contains("LMK"))

        val okRes = LocalLlmManager.evaluateMemoryPreflight(2382L * mb, 16384, "q8_0", 12288L, 7500L, 4096L)
        assertTrue("Qwen3-4B on 12GB device passes", okRes.ok)
        assertFalse("Qwen3-4B on 12GB not clamped", okRes.clamped)
        assertEquals("Qwen3-4B keeps 16384 ctx", 16384, okRes.resolvedCtxSize)

        assertTrue(
            "in-flight > 0 reuses alive server even when probeHealth fails",
            LocalLlmManager.shouldReuseRunningServer(
                true, "qwen3-1.7b", "qwen3-1.7b", "cpu", "cpu", "cpu", 45272, 45272, false, false, 1, false, false
            )
        )

        assertTrue("vulkan request compatible with cpu fallback from vulkan", LocalLlmManager.isBackendCompatibleWithRunning("vulkan", "cpu", "vulkan"))
        assertTrue("cpu request compatible with cpu fallback from vulkan", LocalLlmManager.isBackendCompatibleWithRunning("cpu", "cpu", "vulkan"))
        assertFalse("opencl request not compatible with cpu fallback from vulkan", LocalLlmManager.isBackendCompatibleWithRunning("opencl", "cpu", "vulkan"))
        assertTrue(
            "shouldReuseRunningServer reuses cpu fallback for vulkan request",
            LocalLlmManager.shouldReuseRunningServer(
                true, "qwen3-1.7b", "qwen3-1.7b", "vulkan", "cpu", "vulkan", 45272, 45272, true, true, 0, true, false
            )
        )

        assertTrue(
            "reuseForRequest reuses healthy matching model despite ctxOverride mismatch",
            LocalLlmManager.shouldReuseRunningServer(
                true, "qwen3-1.7b", "qwen3-1.7b", "cpu", "cpu", "cpu", 45272, 45272, false, false, 0, true, true
            )
        )

        val strippedLocal = JSONObject()
            .put("id", LocalLlmManager.LOCAL_PROFILE_ID)
            .put("name", "Local")
            .put("providerId", "custom")
            .put("baseUrl", "http://127.0.0.1:45272/v1")
            .put("wireProtocol", "openai")
            .put("enabled", true)
            .put("models", JSONArray().put(JSONObject().put("modelId", "qwen3-1.7b").put("displayName", "Qwen3 1.7B").put("enabled", true)))
        val restoredNorm = AiProfileStore.normalizeProfileJson(strippedLocal, JSONObject(), 0)
        assertTrue("normalizeProfileJson restores managedLocalLlm", restoredNorm.optBoolean("managedLocalLlm", false))
        assertTrue("normalizeProfileJson restores compactLocalPrompt", restoredNorm.optBoolean("compactLocalPrompt", false))
        assertEquals("normalizeProfileJson restores maxLocalTools=24", AiProfileStore.DEFAULT_MAX_LOCAL_TOOLS, restoredNorm.optInt("maxLocalTools", -1))

        val explicitFalse = JSONObject(strippedLocal.toString()).put("compactLocalPrompt", false)
        val normExplicitFalse = AiProfileStore.normalizeProfileJson(explicitFalse, JSONObject(), 0)
        assertFalse("normalizeProfileJson respects explicit compactLocalPrompt=false", normExplicitFalse.optBoolean("compactLocalPrompt", true))
        assertTrue("normalizeProfileJson still keeps managedLocalLlm=true", normExplicitFalse.optBoolean("managedLocalLlm", false))

        val restoredSpecs = AiProfileStore.extractSpecs(JSONObject().put("profiles", JSONArray().put(strippedLocal)))
        assertEquals("one restored spec", 1, restoredSpecs.size)
        assertTrue("extractSpecs restores managedLocalLlm", restoredSpecs[0].rawJson!!.optBoolean("managedLocalLlm", false))
        assertTrue("extractSpecs restores compactLocalPrompt", restoredSpecs[0].rawJson!!.optBoolean("compactLocalPrompt", false))
        assertEquals("extractSpecs restores maxLocalTools=24", AiProfileStore.DEFAULT_MAX_LOCAL_TOOLS, restoredSpecs[0].rawJson!!.optInt("maxLocalTools", -1))

        val health = AiProfileHealth()
        val now = 10_000_000L
        val raw400Insuff = AiProfileHealth.classifyHttpFailure(400, "{\"error\":\"insufficient context window\"}", null, 60_000L, now)
        health.recordFailure(LocalLlmManager.LOCAL_PROFILE_ID, raw400Insuff, now)
        assertFalse("local-huggingface never hardBlocked on HTTP 400 insufficient", health.isHardBlocked(LocalLlmManager.LOCAL_PROFILE_ID, now + 100L))
        assertFalse("local-huggingface not in cooldown on HTTP 400 insufficient", health.isInCooldown(LocalLlmManager.LOCAL_PROFILE_ID, now + 100L))
        val localProfDecision = AiProfileHealth.classifyHttpFailureForProfile(
            LocalLlmManager.LOCAL_PROFILE_ID, 400, "{\"error\":\"insufficient\"}", null, 60_000L, now
        )
        assertFalse("classifyHttpFailureForProfile never permanent for local", localProfDecision.permanent)
        assertFalse("classifyHttpFailureForProfile never fails over to cloud for local 400", localProfDecision.shouldFailover)

        val raw503 = AiProfileHealth.classifyHttpFailure(503, "Loading model", null, 60_000L, now)
        health.recordFailure(LocalLlmManager.LOCAL_PROFILE_ID, raw503, now)
        health.recordFailure(LocalLlmManager.LOCAL_PROFILE_ID, raw503, now)
        health.recordFailure(LocalLlmManager.LOCAL_PROFILE_ID, raw503, now)
        assertFalse(
            "local-huggingface 503 cooldown expires after 5s cap",
            health.isInCooldown(LocalLlmManager.LOCAL_PROFILE_ID, now + AiProfileHealth.MAX_LOCAL_TRANSIENT_COOLDOWN_MS + 1L)
        )

        val restoredHealth = AiProfileHealth()
        val poisonedPersist = "{\"profiles\":{\"local-huggingface\":{\"status\":\"exhausted\",\"permanent\":true,\"cooldownUntilMs\":9223372036854775807}}}"
        restoredHealth.loadFromPersistJson(poisonedPersist, now)
        assertFalse("poisoned persisted local-huggingface cleared on load", restoredHealth.isHardBlocked(LocalLlmManager.LOCAL_PROFILE_ID, now))
    }

    @Throws(Exception::class)
    private fun testRuntimeInstallCommandLinkerParsingAndLogOffset() {
        val cpuCmd = LocalLlmManager.buildRuntimeInstallCommand("cpu")
        assertTrue(
            "cpu install command updates pkg and installs openssl+libcurl+curl+libc+++llama-cpp",
            cpuCmd == "pkg update && pkg install openssl libcurl curl libc++ llama-cpp"
        )

        val vkCmd = LocalLlmManager.buildRuntimeInstallCommand("vulkan")
        assertTrue(
            "vulkan install command includes vulkan backend and android loader",
            vkCmd.contains("llama-cpp-backend-vulkan") && vkCmd.contains("vulkan-loader-android") && vkCmd.contains("openssl")
        )

        val clCmd = LocalLlmManager.buildRuntimeInstallCommand("opencl")
        assertTrue(
            "opencl install command includes opencl backend and ocl-icd",
            clCmd.contains("llama-cpp-backend-opencl") && clCmd.contains("ocl-icd") && clCmd.contains("openssl")
        )

        val linkerLog = "starting...\n" +
            "CANNOT LINK EXECUTABLE \"/data/user/0/com.paragrav/files/usr/bin/llama-server\": " +
            "library \"libssl.so.4\" not found: needed by /data/user/0/com.paragrav/files/usr/lib/libllama-server-impl.so in namespace (default)\n"
        val extracted = LocalLlmManager.extractLinkerError(linkerLog)
        assertTrue("extractLinkerError finds CANNOT LINK EXECUTABLE libssl.so.4", extracted.contains("CANNOT LINK EXECUTABLE") && extracted.contains("libssl.so.4"))
        assertEquals("extractLinkerError returns empty on healthy log", "", LocalLlmManager.extractLinkerError("llama-server listening on 127.0.0.1:45272\n"))

        val dir = createTempDir("agy-log-offset")
        try {
            val logFile = File(dir, "llama-server.log")
            val oldPart = "CANNOT LINK EXECUTABLE \"/usr/bin/llama-server\": library \"libssl.so.4\" not found\n"
            FileOutputStream(logFile).use { it.write(oldPart.toByteArray(StandardCharsets.UTF_8)) }
            val offset = logFile.length()
            val newPart = "main: server is listening on http://127.0.0.1:45272\n"
            FileOutputStream(logFile, true).use { it.write(newPart.toByteArray(StandardCharsets.UTF_8)) }
            val tailFromOffset = LocalLlmManager.readLogFromOffset(logFile, offset, 4096)
            assertEquals("readLogFromOffset reads only newly appended run output", newPart, tailFromOffset)
            assertEquals("stale historical linker error ignored via readLogFromOffset", "", LocalLlmManager.extractLinkerError(tailFromOffset))
        } finally {
            deleteRecursive(dir)
        }
    }

    @Throws(Exception::class)
    private fun testNpuHardwareDetectionAndPersistence() {
        // 1. Google Tensor G3 / Pixel 8a -> Google TPU
        val pixelSignals = LocalAcceleratorDetector.DeviceHardwareSignals(
            socManufacturer = "Google",
            socModel = "Tensor G3",
            hardware = "akita",
            board = "akita",
            platform = "zuma",
            deviceManufacturer = "Google",
            deviceModel = "Pixel 8a",
            sdkInt = 35,
            presentFiles = setOf("/vendor/lib64/libedgetpu_client.google.so")
        )
        val googleTpu = LocalAcceleratorDetector.classifyHardwareNpu(pixelSignals)
        assertTrue("Google Tensor G3 detected", googleTpu.detected)
        assertEquals("Google Tensor G3 name", "Google TPU", googleTpu.name)
        assertEquals("Google Tensor G3 vendor", "google", googleTpu.vendor)
        assertEquals("Google Tensor G3 kind", "tpu", googleTpu.kind)
        assertEquals("Google Tensor G3 socModel", "Tensor G3", googleTpu.socModel)
        assertTrue("Google Tensor G3 nnapiAvailable", googleTpu.nnapiAvailable)

        // Google Tensor codename only (gs101 / gs201 / zumapro / laguna)
        val gs101 = LocalAcceleratorDetector.classifyHardwareNpu(
            LocalAcceleratorDetector.DeviceHardwareSignals(platform = "gs101", sdkInt = 34)
        )
        assertTrue("gs101 detected", gs101.detected)
        assertEquals("gs101 maps to Google TPU", "Google TPU", gs101.name)

        // 2. Qualcomm Hexagon
        val qcom = LocalAcceleratorDetector.classifyHardwareNpu(
            LocalAcceleratorDetector.DeviceHardwareSignals(
                socManufacturer = "QTI",
                socModel = "SM8650",
                platform = "pineapple",
                sdkInt = 34,
                presentFiles = setOf("/vendor/lib64/libQnnHtp.so")
            )
        )
        assertTrue("Qualcomm detected", qcom.detected)
        assertEquals("Qualcomm name", "Qualcomm Hexagon", qcom.name)
        assertEquals("Qualcomm kind", "htp", qcom.kind)

        // 3. MediaTek APU
        val mtk = LocalAcceleratorDetector.classifyHardwareNpu(
            LocalAcceleratorDetector.DeviceHardwareSignals(
                socManufacturer = "MediaTek",
                socModel = "Dimensity 9300",
                platform = "mt6989",
                sdkInt = 34
            )
        )
        assertTrue("MediaTek detected", mtk.detected)
        assertEquals("MediaTek name", "MediaTek APU", mtk.name)
        assertEquals("MediaTek kind", "apu", mtk.kind)

        // 4. Samsung Exynos NPU
        val samsung = LocalAcceleratorDetector.classifyHardwareNpu(
            LocalAcceleratorDetector.DeviceHardwareSignals(
                socManufacturer = "Samsung",
                socModel = "Exynos 2400",
                platform = "s5e9945",
                sdkInt = 34
            )
        )
        assertTrue("Samsung detected", samsung.detected)
        assertEquals("Samsung name", "Samsung NPU", samsung.name)

        // 5. Generic Android NNAPI fallback on API 27+
        val genericNnapi = LocalAcceleratorDetector.classifyHardwareNpu(
            LocalAcceleratorDetector.DeviceHardwareSignals(
                socManufacturer = "Acme",
                socModel = "GenericARM",
                sdkInt = 34
            )
        )
        assertTrue("Generic API 34 NNAPI detected", genericNnapi.detected)
        assertEquals("Generic API 34 name", "Android NNAPI", genericNnapi.name)
        assertEquals("Generic API 34 kind", "nnapi", genericNnapi.kind)

        // 6. Unknown / pre-NNAPI device
        val noNpu = LocalAcceleratorDetector.classifyHardwareNpu(
            LocalAcceleratorDetector.DeviceHardwareSignals(sdkInt = 26)
        )
        assertFalse("API 26 unknown device not detected", noNpu.detected)
        assertEquals("unknown device kind none", "none", noNpu.kind)

        // 7. Config persistence for "npu" + backwards compatibility
        val filesDir = createTempDir("local-llm-npu-cfg-")
        try {
            val initial = LocalModelStore.loadConfig(filesDir, 8192)
            assertEquals("backwards compatible default backend stays cpu", "cpu", initial.optString("backend"))
            assertTrue("npu isValidBackend", LocalModelStore.isValidBackend("npu"))
            assertTrue("NPU uppercase isValidBackend", LocalModelStore.isValidBackend("NPU"))
            assertFalse("bogus backend rejected", LocalModelStore.isValidBackend("bogus-xpu"))

            val updated = LocalModelStore.updateSettings(filesDir, JSONObject().put("backend", "npu"), 8192)
            assertEquals("updateSettings persists npu", "npu", updated.optString("backend"))
            val reloaded = LocalModelStore.loadConfig(filesDir, 8192)
            assertEquals("loadConfig reloads npu", "npu", reloaded.optString("backend"))
            val redacted = LocalModelStore.toRedactedSettingsJson(reloaded)
            assertEquals("redacted settings exposes npu", "npu", redacted.optString("backend"))

            // Invalid backend resets safely to cpu
            val invalid = LocalModelStore.updateSettings(filesDir, JSONObject().put("backend", "invalid-npu"), 8192)
            assertEquals("invalid backend falls back to cpu", "cpu", invalid.optString("backend"))

            // Pre-install chosen backend is persisted after runtime install succeeds
            assertTrue("persistInstalledBackend saves npu", LocalLlmManager.persistInstalledBackend(filesDir, "npu", 8192))
            assertEquals("persisted npu survives reload", "npu", LocalModelStore.loadConfig(filesDir, 8192).optString("backend"))
            assertFalse("persistInstalledBackend ignores invalid backend", LocalLlmManager.persistInstalledBackend(filesDir, "bogus", 8192))
            assertEquals("invalid install backend preserves npu", "npu", LocalModelStore.loadConfig(filesDir, 8192).optString("backend"))
        } finally {
            deleteRecursive(filesDir)
        }

        // 8. AndroidBridge auto-restart reconciliation when alreadyRunning=true (e.g. npu->cpu fallback switched to cpu)
        val staleState = JSONObject()
            .put("ok", true)
            .put("restartRequired", true)
            .put(
                "server",
                JSONObject()
                    .put("state", "running")
                    .put("running", true)
                    .put("loadedBackend", "cpu")
                    .put("requestedBackend", "npu")
                    .put("npuName", "Google TPU")
                    .put("fallbackReason", "NPU (Google TPU) requested -> falling back to CPU")
                    .put("recentLog", "old log tail\n")
            )
        val alreadyRunningRes = JSONObject()
            .put("ok", true)
            .put("alreadyRunning", true)
            .put(
                "status",
                JSONObject()
                    .put("state", "running")
                    .put("running", true)
                    .put("loadedBackend", "cpu")
                    .put("requestedBackend", "cpu")
                    .put("npuActive", false)
                    .put("npuName", "")
                    .put("fallbackReason", "")
            )
        AndroidBridge.applyLocalLlmAutoRestartResult(staleState, alreadyRunningRes)
        assertFalse("alreadyRunning clears restartRequired", staleState.optBoolean("restartRequired", true))
        assertFalse("alreadyRunning sets restarting=false", staleState.optBoolean("restarting", true))
        assertTrue("alreadyRunning flag propagated", staleState.optBoolean("alreadyRunning", false))
        val refreshedSrv = staleState.getJSONObject("server")
        assertEquals("server.requestedBackend refreshed to cpu", "cpu", refreshedSrv.optString("requestedBackend"))
        assertEquals("server.fallbackReason cleared", "", refreshedSrv.optString("fallbackReason"))
        assertEquals("server.recentLog preserved", "old log tail\n", refreshedSrv.optString("recentLog"))
        assertEquals("server.npuName preserved", "Google TPU", refreshedSrv.optString("npuName"))

        val restartingState = JSONObject().put("ok", true).put("restartRequired", true)
        AndroidBridge.applyLocalLlmAutoRestartResult(restartingState, JSONObject().put("ok", true).put("starting", true))
        assertTrue("starting=true sets restarting=true", restartingState.optBoolean("restarting", false))
        assertTrue("starting=true keeps restartRequired=true", restartingState.optBoolean("restartRequired", false))
    }

    @Throws(Exception::class)
    private fun testNpuDeviceParsingLaunchPlanAndFallback() {
        // 1. Parse `llama-server --list-devices` outputs
        val noneDevs = LocalAcceleratorDetector.parseListDevicesOutput("Available devices:\n  (none)\n")
        assertEquals("empty (none) device list", 0, noneDevs.size)

        val mixedOutput = """
            ggml_vulkan: Found 1 Vulkan devices:
            ggml_vulkan: 0 = Mali-G715
            Available devices:
              Vulkan0: Mali-G715 (4096 MiB, 4096 MiB free)
              HTP0: Qualcomm Hexagon HTP (8192 MiB, 8192 MiB free)
              OpenCL0: Adreno (TM) 750 (6144 MiB, 6144 MiB free)
        """.trimIndent()
        val parsedMixed = LocalAcceleratorDetector.parseListDevicesOutput(mixedOutput)
        assertEquals("parsed 3 devices", 3, parsedMixed.size)
        assertEquals("Vulkan0 category", "vulkan", parsedMixed[0].category)
        assertEquals("HTP0 category", "npu", parsedMixed[1].category)
        assertEquals("OpenCL0 category", "opencl", parsedMixed[2].category)

        val tpuOutput = "Available devices:\n  TPU0: Google TPU EdgeTPU Delegate\n"
        val parsedTpu = LocalAcceleratorDetector.parseListDevicesOutput(tpuOutput)
        assertEquals("parsed TPU0", 1, parsedTpu.size)
        assertEquals("TPU0 category npu", "npu", parsedTpu[0].category)

        // 2. Native NPU device available -> launches with --device HTP0 and -ngl 99
        val qcomHw = LocalAcceleratorDetector.NpuHardwareInfo(
            detected = true, name = "Qualcomm Hexagon", vendor = "qualcomm",
            kind = "htp", socModel = "SM8650", nnapiAvailable = true
        )
        val probeWithHtp = LocalAcceleratorDetector.RuntimeDeviceProbeResult(
            probed = true,
            devices = parsedMixed,
            hasNpuBackendLib = true,
            hasVulkanBackendLib = true,
            hasOpenClBackendLib = true
        )
        val nativePlan = LocalLlmManager.resolveBackendLaunchPlan("npu", qcomHw, probeWithHtp)
        assertEquals("native NPU effectiveBackend", "npu", nativePlan.effectiveBackend)
        assertEquals("native NPU deviceArg", "HTP0", nativePlan.deviceArg)
        assertTrue("native NPU active", nativePlan.npuActive)
        assertFalse("native NPU no fallback", nativePlan.fallbackUsed)
        assertEquals("native NPU fallbackReason empty", "", nativePlan.fallbackReason)
        assertEquals("native NPU offloadLayers 99", 99, nativePlan.offloadLayers)

        val nativeCmd = LocalLlmManager.buildServerCommand(
            "/data/usr/bin/llama-server", 45272, "/data/local_models/m.gguf", "qwen3-4b",
            8192, 4, "q8_0", nativePlan.effectiveBackend, 0, nativePlan.deviceArg
        )
        assertTrue("native NPU cmd has --device", nativeCmd.contains("--device"))
        assertEquals("native NPU --device HTP0", "HTP0", nativeCmd[nativeCmd.indexOf("--device") + 1])
        assertEquals("native NPU -ngl 99", "99", nativeCmd[nativeCmd.indexOf("-ngl") + 1])

        // 3. Google TPU hardware detected, no native NPU ggml backend, no GPU -> graceful CPU fallback
        val googleHw = LocalAcceleratorDetector.NpuHardwareInfo(
            detected = true, name = "Google TPU", vendor = "google",
            kind = "tpu", socModel = "Tensor G3", nnapiAvailable = true
        )
        val probeCpuOnly = LocalAcceleratorDetector.RuntimeDeviceProbeResult(
            probed = true,
            devices = emptyList(),
            hasNpuBackendLib = false,
            hasVulkanBackendLib = false,
            hasOpenClBackendLib = false
        )
        val cpuFallbackPlan = LocalLlmManager.resolveBackendLaunchPlan("npu", googleHw, probeCpuOnly)
        assertEquals("Google TPU CPU fallback effectiveBackend", "cpu", cpuFallbackPlan.effectiveBackend)
        assertEquals("Google TPU CPU fallback deviceArg empty", "", cpuFallbackPlan.deviceArg)
        assertFalse("Google TPU CPU fallback npuActive false", cpuFallbackPlan.npuActive)
        assertTrue("Google TPU CPU fallback used", cpuFallbackPlan.fallbackUsed)
        assertEquals("Google TPU npuName preserved", "Google TPU", cpuFallbackPlan.npuName)
        assertTrue(
            "fallbackReason mentions Google TPU and CPU",
            cpuFallbackPlan.fallbackReason.contains("Google TPU") && cpuFallbackPlan.fallbackReason.contains("CPU")
        )

        val cpuFallbackCmd = LocalLlmManager.buildServerCommand(
            "/data/usr/bin/llama-server", 45272, "/data/local_models/m.gguf", "qwen3-4b",
            8192, 4, "q8_0", cpuFallbackPlan.effectiveBackend, 0, cpuFallbackPlan.deviceArg
        )
        assertFalse("CPU fallback omits --device", cpuFallbackCmd.contains("--device"))
        assertEquals("CPU fallback -ngl 0", "0", cpuFallbackCmd[cpuFallbackCmd.indexOf("-ngl") + 1])

        // 4. Google TPU hardware detected, no native NPU backend, Vulkan available -> falls back to Vulkan
        val probeVulkanOnly = LocalAcceleratorDetector.RuntimeDeviceProbeResult(
            probed = true,
            devices = listOf(LocalAcceleratorDetector.RuntimeDevice("Vulkan0", "Mali-G715", "vulkan")),
            hasNpuBackendLib = false,
            hasVulkanBackendLib = true,
            hasOpenClBackendLib = false
        )
        val vkFallbackPlan = LocalLlmManager.resolveBackendLaunchPlan("npu", googleHw, probeVulkanOnly)
        assertEquals("Google TPU Vulkan fallback effectiveBackend", "vulkan", vkFallbackPlan.effectiveBackend)
        assertEquals("Google TPU Vulkan fallback deviceArg", "Vulkan0", vkFallbackPlan.deviceArg)
        assertFalse("Google TPU Vulkan fallback npuActive false", vkFallbackPlan.npuActive)
        assertTrue("Google TPU Vulkan fallback used", vkFallbackPlan.fallbackUsed)
        assertTrue(
            "Vulkan fallbackReason mentions Google TPU and VULKAN",
            vkFallbackPlan.fallbackReason.contains("Google TPU") && vkFallbackPlan.fallbackReason.contains("VULKAN")
        )

        // 5. Fallback anti-loop backend compatibility checks
        assertTrue("npu request compatible with cpu fallback from npu", LocalLlmManager.isBackendCompatibleWithRunning("npu", "cpu", "npu"))
        assertTrue("npu request compatible with vulkan fallback from npu", LocalLlmManager.isBackendCompatibleWithRunning("npu", "vulkan", "npu"))
        assertTrue("npu request compatible with opencl fallback from npu", LocalLlmManager.isBackendCompatibleWithRunning("npu", "opencl", "npu"))
        assertTrue("npu request compatible with native npu", LocalLlmManager.isBackendCompatibleWithRunning("npu", "npu", "npu"))
        assertFalse("npu request NOT compatible with plain cpu run", LocalLlmManager.isBackendCompatibleWithRunning("npu", "cpu", "cpu"))
        assertFalse("cpu request NOT compatible with vulkan fallback from npu", LocalLlmManager.isBackendCompatibleWithRunning("cpu", "vulkan", "npu"))

        // 6. Runtime install command for npu installs safe base llama-cpp without broken package names
        val npuInstallCmd = LocalLlmManager.buildRuntimeInstallCommand("npu")
        assertEquals(
            "npu install command uses valid base llama-cpp packages",
            "pkg update && pkg install openssl libcurl curl libc++ llama-cpp",
            npuInstallCmd
        )

        // 7. Runtime NPU JSON snapshot
        val npuJson = LocalAcceleratorDetector.buildRuntimeNpuJson(googleHw, probeCpuOnly, "cpu")
        assertTrue("runtime.npu hardwareDetected", npuJson.optBoolean("hardwareDetected"))
        assertEquals("runtime.npu name", "Google TPU", npuJson.optString("name"))
        assertFalse("runtime.npu nativeSupported false on CPU-only probe", npuJson.optBoolean("nativeSupported"))
        assertEquals("runtime.npu fallbackBackend cpu", "cpu", npuJson.optString("fallbackBackend"))
        assertTrue("runtime.npu statusMessage mentions Google TPU", npuJson.optString("statusMessage").contains("Google TPU"))
    }

    @Test
    @Throws(Exception::class)
    fun testCpuHardwareTuningAndFlagCaps() {
        // 1. Android big.LITTLE perf core detection
        val (perf4, prime1) = LocalAcceleratorDetector.computePerfCoreCount(
            listOf(1800000, 1800000, 1800000, 1800000, 2400000, 2400000, 2400000, 3000000)
        )
        assertEquals("1+3+4 perf core count", 4, perf4)
        assertEquals("1+3+4 prime core count", 1, prime1)
        assertEquals("uniform cores returns 0,0", 0 to 0, LocalAcceleratorDetector.computePerfCoreCount(listOf(2000000, 2000000)))
        assertEquals("recommended threads uses perf cores", 4, LocalAcceleratorDetector.computeRecommendedThreads(8, 4))
        assertEquals("recommended threads fallback", 6, LocalAcceleratorDetector.computeRecommendedThreads(8, 0))

        // 2. ARM64 feature parsing
        val feats = LocalAcceleratorDetector.parseCpuFeatures(
            "processor : 0\nFeatures : fp asimd asimddp asimdhp i8mm bf16 sve2\n"
        )
        assertEquals("parsed ARM64 SIMD features", listOf("dotprod", "i8mm", "fp16", "bf16", "sve2"), feats)

        // 3. llama-server --help capability probing + buildServerCommand(ServerLaunchOptions, caps)
        val caps = LocalLlmManager.parseLlamaHelpFlags(
            """
            --batch-size N
            --ubatch-size N
            --threads-batch N
            --cache-reuse N
            -ctk, --cache-type-k TYPE
            -ctv, --cache-type-v TYPE
            -ngl, --n-gpu-layers N
            -fa, --flash-attn [on|off|auto]
            --no-mmap
            --mmap
            --mlock
            --jinja
            --reasoning-budget N
            """.trimIndent()
        )
        assertTrue("caps probed", caps.probed)
        assertTrue("caps has threadsBatch/cacheReuse/mlock/noMmap/mmap", caps.hasThreadsBatch && caps.hasCacheReuse && caps.hasMlock && caps.hasNoMmap && caps.hasMmap)
        assertTrue("caps flashAttnTakesArg", caps.flashAttnTakesArg)

        val tunedCmd = LocalLlmManager.buildServerCommand(
            LocalLlmManager.ServerLaunchOptions(
                binaryPath = "/data/usr/bin/llama-server",
                port = 45272,
                modelPath = "/data/local_models/m.gguf",
                modelId = "qwen3-4b",
                contextSize = 8192,
                threads = 6,
                kvCacheQuant = "q8_0",
                backend = "vulkan",
                reasoningBudget = 0,
                deviceId = "Vulkan0",
                gpuLayers = 24,
                threadsBatch = 4,
                batchSize = 1024,
                ubatchSize = 512,
                flashAttn = "on",
                cacheReuse = 128,
                mmapMode = "no_mmap",
                mlock = true
            ),
            caps
        )
        assertEquals("tuned threadsBatch -tb 4", "4", tunedCmd[tunedCmd.indexOf("-tb") + 1])
        assertEquals("tuned batch -b 1024", "1024", tunedCmd[tunedCmd.indexOf("-b") + 1])
        assertEquals("tuned ubatch -ub 512", "512", tunedCmd[tunedCmd.indexOf("-ub") + 1])
        assertEquals("tuned cacheReuse 128", "128", tunedCmd[tunedCmd.indexOf("--cache-reuse") + 1])
        assertEquals("tuned gpuLayers -ngl 24", "24", tunedCmd[tunedCmd.indexOf("-ngl") + 1])
        assertEquals("tuned flash-attn on", "on", tunedCmd[tunedCmd.indexOf("--flash-attn") + 1])
        assertTrue("tuned --no-mmap emitted", tunedCmd.contains("--no-mmap"))
        assertTrue("tuned --mlock emitted", tunedCmd.contains("--mlock"))

        // Unprobed baseline omits unprobed optional flags (--no-mmap, --mlock)
        val baselineCmd = LocalLlmManager.buildServerCommand(
            LocalLlmManager.ServerLaunchOptions(
                binaryPath = "/data/usr/bin/llama-server",
                port = 45272,
                modelPath = "/data/local_models/m.gguf",
                modelId = "qwen3-4b",
                contextSize = 8192,
                threads = 4,
                kvCacheQuant = "q8_0",
                backend = "cpu",
                mmapMode = "no_mmap",
                mlock = true
            ),
            null
        )
        assertFalse("unprobed omits --no-mmap", baselineCmd.contains("--no-mmap"))
        assertFalse("unprobed omits --mlock", baselineCmd.contains("--mlock"))

        // 4. Config persistence + clamping for new fields
        val filesDir = createTempDir("local-llm-tuning-")
        try {
            val updated = LocalModelStore.updateSettings(
                filesDir,
                JSONObject()
                    .put("perfPreset", "fast")
                    .put("gpuLayers", 32)
                    .put("threadsBatch", 4)
                    .put("batchSize", 512)
                    .put("ubatchSize", 1024) // clamped to batchSize
                    .put("flashAttn", "on")
                    .put("cacheReuse", 128)
                    .put("mmapMode", "no_mmap")
                    .put("mlock", true),
                16384
            )
            assertEquals("perfPreset persisted", "fast", updated.optString("perfPreset"))
            assertEquals("gpuLayers persisted", 32, updated.optInt("gpuLayers"))
            assertEquals("threadsBatch persisted", 4, updated.optInt("threadsBatch"))
            assertEquals("ubatchSize clamped <= batchSize", 512, updated.optInt("ubatchSize"))
            assertEquals("flashAttn persisted", "on", updated.optString("flashAttn"))
            assertEquals("cacheReuse persisted", 128, updated.optInt("cacheReuse"))
            assertEquals("mmapMode persisted", "no_mmap", updated.optString("mmapMode"))
            assertTrue("mlock persisted", updated.optBoolean("mlock"))

            // Boolean flashAttn accepted on legacy/desktop callers -> mapped to on/off
            val boolFa = LocalModelStore.updateSettings(filesDir, JSONObject().put("flashAttn", false), 16384)
            assertEquals("boolean flashAttn=false -> off", "off", boolFa.optString("flashAttn"))

            val redacted = LocalModelStore.toRedactedSettingsJson(updated)
            assertEquals("redacted perfPreset", "fast", redacted.optString("perfPreset"))
            assertEquals("redacted batchSize", 512, redacted.optInt("batchSize"))
        } finally {
            deleteRecursive(filesDir)
        }
    }

    @Test
    @Throws(Exception::class)
    fun runSuite() {
        passed = 0
        testCatalogAndValidation()
        testGgufMagicAndModelSlug()
        testConfigPermissionsAndTokenRedaction()
        testResumableDownloadLoopback()
        testCommandBuilderIdleAndProfileSync()
        testProfileRoundTripAndCatalogCompatibility()
        testBeginEndRequestIdleProtection()
        testCorruptConfigAndHfTokenHardening()
        testHubRedirectValidationAndAuthStripping()
        testPropsCapAndBridgeJsEscaping()
        testPreflightRamGuardReuseAndProfileDurability()
        testRuntimeInstallCommandLinkerParsingAndLogOffset()
        testNpuHardwareDetectionAndPersistence()
        testNpuDeviceParsingLaunchPlanAndFallback()
        testCpuHardwareTuningAndFlagCaps()
        println("LocalLlmTest: $passed assertions passed.")
    }

    companion object {
        @JvmStatic
        @Throws(Exception::class)
        fun main(args: Array<String>) {
            LocalLlmTest().runSuite()
        }
    }
}

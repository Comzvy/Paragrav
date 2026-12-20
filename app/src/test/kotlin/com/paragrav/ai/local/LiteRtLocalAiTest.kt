package com.paragrav.ai.local

import com.google.ai.edge.litertlm.LiteRtLmJni
import com.google.ai.edge.litertlm.LiteRtLmJniException
import com.google.ai.edge.litertlm.SamplerConfig
import com.google.ai.edge.litertlm.ThinkingConfig
import com.paragrav.util.DocumentsContractHelper
import org.json.JSONArray
import org.json.JSONObject
import org.junit.Test
import java.io.BufferedReader
import java.io.File
import java.io.FileOutputStream
import java.io.IOException
import java.io.InputStreamReader
import java.net.HttpURLConnection
import java.net.URL
import java.nio.charset.StandardCharsets
import java.nio.file.Files
import java.security.MessageDigest
import java.util.Collections
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicBoolean
import java.util.zip.ZipEntry
import java.util.zip.ZipOutputStream

/**
 * Pure-JVM unit tests covering:
 * - `.litertlm`, `.litert`, and `.gguf` format & header validation ([LocalModelFormat])
 * - Multi-format Hugging Face discovery, file listing & NPU SoC ranking ([HuggingFaceCatalog])
 * - Official Google Maven LiteRT-LM runtime verification & zip-slip defense ([LiteRtLmRuntimeStore])
 * - LiteRT-LM NPU -> GPU -> CPU fallback planning & `.litert` symlink bridge ([LiteRtLmEngineHost])
 * - OpenAI <-> LiteRT-LM loopback HTTP/SSE translation & live server ([LiteRtLmHttpServer])
 * - Internal-storage zero-copy opening, storage scan, SAF path resolution & CRITICAL deletion safety
 *   guaranteeing original files in `/storage/emulated/0/...` are NEVER deleted ([LocalModelStore])
 */
class LiteRtLocalAiTest {

    private var passed = 0

    private fun assertTrue(label: String, cond: Boolean) {
        if (!cond) throw AssertionError("$label: expected true")
        passed++
    }

    private fun assertFalse(label: String, cond: Boolean) {
        if (cond) throw AssertionError("$label: expected false")
        passed++
    }

    private fun assertEquals(label: String, expected: Any?, actual: Any?) {
        if (if (expected == null) actual != null else expected != actual) {
            throw AssertionError("$label: expected <$expected> but got <$actual>")
        }
        passed++
    }

    @Throws(IOException::class)
    private fun createTempDir(prefix: String): File {
        val dir = Files.createTempDirectory(prefix).toFile()
        dir.deleteOnExit()
        return dir
    }

    private fun deleteRecursive(f: File?) {
        if (f == null || !f.exists()) return
        if (f.isDirectory && !Files.isSymbolicLink(f.toPath())) {
            f.listFiles()?.forEach { deleteRecursive(it) }
        }
        f.delete()
    }

    private fun writeBytes(file: File, bytes: ByteArray): File {
        file.parentFile?.mkdirs()
        FileOutputStream(file).use { it.write(bytes) }
        return file
    }

    private fun makeValidLiteRtLmBytes(extra: String = "payload"): ByteArray =
        ("LITERTLM\u0001\u0000\u0000\u0000$extra" + "x".repeat(2048)).toByteArray(StandardCharsets.US_ASCII)

    private fun makeValidGgufBytes(extra: String = "payload"): ByteArray =
        ("GGUF\u0003\u0000\u0000\u0000$extra" + "y".repeat(2048)).toByteArray(StandardCharsets.US_ASCII)

    private fun makeValidZipLiteRtBytes(): ByteArray {
        val header = byteArrayOf(0x50, 0x4B, 0x03, 0x04, 0x14, 0x00, 0x00, 0x00)
        return header + ByteArray(2048) { 0x41 }
    }

    private fun makeValidFlatBufferLiteRtBytes(tag: String): ByteArray {
        val out = ByteArray(2056) { 0x22 }
        out[0] = 0x18; out[1] = 0x00; out[2] = 0x00; out[3] = 0x00
        val tagBytes = tag.toByteArray(StandardCharsets.US_ASCII)
        System.arraycopy(tagBytes, 0, out, 4, 4)
        return out
    }

    private fun sha256Hex(bytes: ByteArray): String {
        val digest = MessageDigest.getInstance("SHA-256").digest(bytes)
        val chars = "0123456789abcdef".toCharArray()
        val out = CharArray(digest.size * 2)
        for (i in digest.indices) {
            val v = digest[i].toInt() and 0xFF
            out[i * 2] = chars[v ushr 4]
            out[i * 2 + 1] = chars[v and 0x0F]
        }
        return String(out)
    }

    private fun testFormatParsingAndHeaders() {
        assertEquals("gguf ext", LocalModelFormat.GGUF, LocalModelFormat.fromFilename("Qwen3-4B-Q4_K_M.gguf"))
        assertEquals("litertlm ext", LocalModelFormat.LITERTLM, LocalModelFormat.fromFilename("gemma-4-E2B-it.litertlm"))
        assertEquals("litert ext uppercase", LocalModelFormat.LITERT, LocalModelFormat.fromFilename("MODEL.LITERT"))
        assertEquals("nested litertlm", LocalModelFormat.LITERTLM, LocalModelFormat.fromFilename("npu/gemma_G5.litertlm"))
        assertEquals("unsupported safetensors", null, LocalModelFormat.fromFilename("model.safetensors"))
        assertEquals("unsupported task", null, LocalModelFormat.fromFilename("model.task"))

        assertTrue("valid nested HF path", LocalModelFormat.isValidHfModelPath("npu/gemma_G5.litertlm"))
        assertTrue("valid root litert", LocalModelFormat.isValidHfModelPath("qwen3.litert"))
        assertFalse("reject traversal HF path", LocalModelFormat.isValidHfModelPath("../secret.litertlm"))
        assertFalse("reject nested traversal", LocalModelFormat.isValidHfModelPath("a/../b.litertlm"))
        assertFalse("reject leading slash", LocalModelFormat.isValidHfModelPath("/root/m.litertlm"))
        assertFalse("reject backslash", LocalModelFormat.isValidHfModelPath("a\\b.litertlm"))
        assertFalse("reject over-nested path", LocalModelFormat.isValidHfModelPath("a/b/c/d/e.litertlm"))
        assertFalse("reject unsupported ext", LocalModelFormat.isValidHfModelPath("README.md"))

        // Target SoC & accelerator hint parsing
        val g5 = LocalModelFormat.parseArtifactTargetHint("gemma-4-E2B-it_Google_Tensor_G5.litertlm", LocalModelFormat.LITERTLM)
        assertEquals("G5 vendor", "google", g5.targetVendor)
        assertEquals("G5 accel", "npu", g5.acceleratorHint)
        assertTrue("G5 android compat", g5.androidCompatible)
        assertTrue("G5 label mentions Google Tensor", g5.targetLabel.contains("Google Tensor"))

        val qcom = LocalModelFormat.parseArtifactTargetHint("qwen3_Qualcomm_QCS8275.litertlm", LocalModelFormat.LITERTLM)
        assertEquals("Qcom vendor", "qualcomm", qcom.targetVendor)
        assertEquals("Qcom accel", "npu", qcom.acceleratorHint)
        assertTrue("Qcom android compat", qcom.androidCompatible)

        val mtk = LocalModelFormat.parseArtifactTargetHint("gemma-4-E2B-it_mtk_mt6993.litertlm", LocalModelFormat.LITERTLM)
        assertEquals("MTK vendor", "mediatek", mtk.targetVendor)
        assertEquals("MTK accel", "npu", mtk.acceleratorHint)
        assertTrue("MTK android compat", mtk.androidCompatible)

        val uncomp = LocalModelFormat.parseArtifactTargetHint("gemma_NPU_Uncompiled.litertlm", LocalModelFormat.LITERTLM)
        assertEquals("Uncompiled vendor", "any", uncomp.targetVendor)
        assertEquals("Uncompiled accel", "npu", uncomp.acceleratorHint)
        assertTrue("Uncompiled android compat", uncomp.androidCompatible)

        val gpuArt = LocalModelFormat.parseArtifactTargetHint("qwen3-0.6b-gpu.litertlm", LocalModelFormat.LITERTLM)
        assertEquals("GPU accel", "gpu", gpuArt.acceleratorHint)
        assertTrue("GPU android compat", gpuArt.androidCompatible)

        val webArt = LocalModelFormat.parseArtifactTargetHint("gemma-4-E2B-it-web.litertlm", LocalModelFormat.LITERTLM)
        assertFalse("web artifact not android compatible", webArt.androidCompatible)
        val intelArt = LocalModelFormat.parseArtifactTargetHint("gemma_intel_npu.litertlm", LocalModelFormat.LITERTLM)
        assertFalse("intel artifact not android compatible", intelArt.androidCompatible)

        // Magic header verification
        val dir = createTempDir("litert-hdr-")
        try {
            val fLiteRtLm = writeBytes(File(dir, "ok.litertlm"), makeValidLiteRtLmBytes())
            val fLiteRtZip = writeBytes(File(dir, "ok-zip.litert"), makeValidZipLiteRtBytes())
            val fLiteRtTfl = writeBytes(File(dir, "ok-tfl3.litert"), makeValidFlatBufferLiteRtBytes("TFL3"))
            val fLiteRtLtrt = writeBytes(File(dir, "ok-ltrt.litert"), makeValidFlatBufferLiteRtBytes("LTRT"))
            val fLiteRtLmNamedLiteRt = writeBytes(File(dir, "ok-lm.litert"), makeValidLiteRtLmBytes())
            val fGguf = writeBytes(File(dir, "ok.gguf"), makeValidGgufBytes())
            val fCorrupt = writeBytes(File(dir, "bad.litertlm"), "<html>404</html>".toByteArray(StandardCharsets.US_ASCII))
            val fShort = writeBytes(File(dir, "short.litert"), byteArrayOf(1, 2, 3))

            assertTrue("valid .litertlm magic", LocalModelFormat.isValidModelHeader(fLiteRtLm, LocalModelFormat.LITERTLM))
            assertTrue("valid .litert ZIP magic", LocalModelFormat.isValidModelHeader(fLiteRtZip, LocalModelFormat.LITERT))
            assertTrue("valid .litert TFL3 magic", LocalModelFormat.isValidModelHeader(fLiteRtTfl, LocalModelFormat.LITERT))
            assertTrue("valid .litert LTRT magic", LocalModelFormat.isValidModelHeader(fLiteRtLtrt, LocalModelFormat.LITERT))
            assertTrue("valid .litert with LITERTLM magic", LocalModelFormat.isValidModelHeader(fLiteRtLmNamedLiteRt, LocalModelFormat.LITERT))
            assertTrue("valid .gguf magic", LocalModelFormat.isValidModelHeader(fGguf, LocalModelFormat.GGUF))
            assertFalse("reject GGUF as litertlm", LocalModelFormat.isValidModelHeader(fGguf, LocalModelFormat.LITERTLM))
            assertFalse("reject HTML as litertlm", LocalModelFormat.isValidModelHeader(fCorrupt, LocalModelFormat.LITERTLM))
            assertFalse("reject short file", LocalModelFormat.isValidModelHeader(fShort, LocalModelFormat.LITERT))
        } finally {
            deleteRecursive(dir)
        }
    }

    private fun testMultiFormatHuggingFaceCatalog() {
        val curated = HuggingFaceCatalog.getCuratedCatalog()
        val liteRtEntries = curated.filter { it.format.isLiteRt }
        assertEquals("5 curated LiteRT-LM NPU entries", 5, liteRtEntries.size)
        for (entry in liteRtEntries) {
            assertTrue("curated LiteRT repo valid: ${entry.repoId}", HuggingFaceCatalog.validateRepoId(entry.repoId))
            assertTrue("curated LiteRT filename valid: ${entry.filename}", HuggingFaceCatalog.validateModelFilename(entry.filename))
            assertTrue("curated LiteRT npuReady", entry.toJson(12288, 8192, 40000).optBoolean("npuReady"))
            val url = HuggingFaceCatalog.buildDownloadUrl(entry.repoId, entry.filename)
            assertTrue("curated download url is https huggingface", url.startsWith("https://huggingface.co/"))
        }

        // Quantization tag extraction for LiteRT & GGUF
        assertEquals("extract INT4", "INT4", HuggingFaceCatalog.extractQuantizationTag("Qwen3-0.6B_int4.litertlm"))
        assertEquals("extract DYN_INT4", "DYN_INT4", HuggingFaceCatalog.extractQuantizationTag("gemma_dynamic_int4.litertlm"))
        assertEquals("extract INT8", "INT8", HuggingFaceCatalog.extractQuantizationTag("model-int8-npu.litert"))
        assertEquals("extract FP16", "FP16", HuggingFaceCatalog.extractQuantizationTag("model_fp16.litertlm"))

        // Repo file parsing & vendor-aware NPU sorting
        val fakeRepo = JSONObject().apply {
            put("gated", false)
            put("siblings", JSONArray().apply {
                put(JSONObject().put("rfilename", "README.md").put("size", 2048))
                put(JSONObject().put("rfilename", "mmproj-model-f16.gguf").put("size", 100_000_000))
                put(JSONObject().put("rfilename", "gemma-4-E2B-it-web.litertlm").put("size", 1_800_000_000))
                put(JSONObject().put("rfilename", "gemma-4-E2B-it-Q4_K_M.gguf").put("size", 1_900_000_000))
                put(JSONObject().put("rfilename", "gemma-4-E2B-it_Qualcomm_SM8750.litertlm").put("size", 2_000_000_000))
                put(JSONObject().put("rfilename", "gemma-4-E2B-it_Google_Tensor_G5.litertlm").put("size", 2_100_000_000))
                put(JSONObject().put("rfilename", "gemma-4-E2B-it_custom.litert").put("size", 1_500_000_000))
            })
        }
        val parsed = HuggingFaceCatalog.parseRepoModelFilesJson(
            "litert-community/gemma-4-E2B-it-litert-lm",
            fakeRepo,
            12288,
            8192,
            40000,
            "google"
        )
        assertTrue("repo parse ok", parsed.optBoolean("ok"))
        val files = parsed.optJSONArray("files")!!
        assertEquals("5 valid model files parsed (README + mmproj skipped)", 5, files.length())
        assertEquals(
            "Google Tensor NPU build ranked #1 on Google device",
            "gemma-4-E2B-it_Google_Tensor_G5.litertlm",
            files.getJSONObject(0).optString("filename")
        )
        assertEquals(
            "Non-Android web build ranked last",
            "gemma-4-E2B-it-web.litertlm",
            files.getJSONObject(files.length() - 1).optString("filename")
        )
        assertFalse(
            "Non-Android web build marked androidCompatible=false",
            files.getJSONObject(files.length() - 1).optBoolean("androidCompatible", true)
        )

        // Nested URL preserves safe slash path segments
        val nestedUrl = HuggingFaceCatalog.buildDownloadUrl("litert-community/test-repo", "npu/model-v1.litertlm")
        assertEquals(
            "nested download URL",
            "https://huggingface.co/litert-community/test-repo/resolve/main/npu/model-v1.litertlm?download=true",
            nestedUrl
        )
    }

    private fun testLiteRtRuntimeStoreSecurityAndExtraction() {
        // Verify pinned artifact manifest integrity
        assertTrue("pinned artifacts non-empty", LiteRtLmRuntimeStore.PINNED_ARTIFACTS.size >= 6)
        for (art in LiteRtLmRuntimeStore.PINNED_ARTIFACTS) {
            assertTrue("pinned url allowed: ${art.id}", LiteRtLmRuntimeStore.isAllowedMavenUrl(art.url))
            assertEquals("pinned AAR sha256 length: ${art.id}", 64, art.aarSha256.length)
            for (so in art.soEntries) {
                assertEquals("pinned SO sha256 length: ${so.outputName}", 64, so.sha256.length)
                assertTrue("SO path under jni/arm64-v8a", so.zipEntryPath.startsWith("jni/arm64-v8a/"))
            }
        }

        // URL allowlist negative checks
        assertFalse("reject http maven", LiteRtLmRuntimeStore.isAllowedMavenUrl("http://dl.google.com/dl/android/maven2/com/google/ai/edge/a.aar"))
        assertFalse("reject wrong host", LiteRtLmRuntimeStore.isAllowedMavenUrl("https://evil.example/dl/android/maven2/com/google/ai/edge/a.aar"))
        assertFalse("reject userinfo", LiteRtLmRuntimeStore.isAllowedMavenUrl("https://u:p@dl.google.com/dl/android/maven2/com/google/ai/edge/a.aar"))
        assertFalse("reject wrong path", LiteRtLmRuntimeStore.isAllowedMavenUrl("https://dl.google.com/other/a.aar"))
        assertFalse("reject non-443 port", LiteRtLmRuntimeStore.isAllowedMavenUrl("https://dl.google.com:8443/dl/android/maven2/com/google/ai/edge/a.aar"))

        // Synthetic AAR extraction + SHA-256 verification + zip-slip safety
        val dir = createTempDir("litert-rt-")
        try {
            val libDir = File(dir, "lib").apply { mkdirs() }
            val soBytes = byteArrayOf(0x7F, 'E'.code.toByte(), 'L'.code.toByte(), 'F'.code.toByte(), 2, 1, 1, 0) +
                "fake-litert-so".toByteArray(StandardCharsets.US_ASCII)
            val soHash = sha256Hex(soBytes)
            val aarFile = File(dir, "test.aar")
            ZipOutputStream(FileOutputStream(aarFile)).use { zos ->
                // Benign zip-slip entry that must NEVER escape libDir
                zos.putNextEntry(ZipEntry("../../escaped.so"))
                zos.write("EVIL".toByteArray(StandardCharsets.US_ASCII))
                zos.closeEntry()
                // Target arm64-v8a library
                zos.putNextEntry(ZipEntry("jni/arm64-v8a/${LiteRtLmRuntimeStore.LIB_LITERT}"))
                zos.write(soBytes)
                zos.closeEntry()
            }

            val specOk = LiteRtLmRuntimeStore.SoSpec(
                zipEntryPath = "jni/arm64-v8a/${LiteRtLmRuntimeStore.LIB_LITERT}",
                outputName = LiteRtLmRuntimeStore.LIB_LITERT,
                sha256 = soHash
            )
            val count = LiteRtLmRuntimeStore.extractSoEntriesFromAar(aarFile, libDir, listOf(specOk))
            assertEquals("extracted 1 .so", 1, count)
            assertTrue("libLiteRt.so extracted", File(libDir, LiteRtLmRuntimeStore.LIB_LITERT).isFile)
            assertFalse("zip-slip did not escape", File(dir, "escaped.so").exists())
            assertFalse("zip-slip not created in parent", File(dir.parentFile, "escaped.so").exists())

            // Tampered SHA-256 MUST fail and never leave corrupted file behind
            val tamperedDir = File(dir, "lib_tampered").apply { mkdirs() }
            val specBad = LiteRtLmRuntimeStore.SoSpec(
                zipEntryPath = "jni/arm64-v8a/${LiteRtLmRuntimeStore.LIB_LITERT}",
                outputName = LiteRtLmRuntimeStore.LIB_LITERT,
                sha256 = "0".repeat(64)
            )
            var threwHash = false
            try {
                LiteRtLmRuntimeStore.extractSoEntriesFromAar(aarFile, tamperedDir, listOf(specBad))
            } catch (_: IOException) {
                threwHash = true
            }
            assertTrue("tampered SO SHA-256 rejected", threwHash)
            assertFalse("no corrupted SO left on disk", File(tamperedDir, LiteRtLmRuntimeStore.LIB_LITERT).exists())

            // Blank/missing SHA-256 MUST fail closed and never silently bypass verification
            val blankShaSpec = LiteRtLmRuntimeStore.SoSpec(
                zipEntryPath = "jni/arm64-v8a/${LiteRtLmRuntimeStore.LIB_LITERT}",
                outputName = LiteRtLmRuntimeStore.LIB_LITERT,
                sha256 = ""
            )
            var threwBlankSha = false
            try {
                LiteRtLmRuntimeStore.extractSoEntriesFromAar(aarFile, tamperedDir, listOf(blankShaSpec))
            } catch (_: IOException) {
                threwBlankSha = true
            }
            assertTrue("blank SO SHA-256 fails closed", threwBlankSha)
            assertFalse("no unverified SO left on disk", File(tamperedDir, LiteRtLmRuntimeStore.LIB_LITERT).exists())

            // Vendor NPU dispatch detection
            writeBytes(File(libDir, LiteRtLmRuntimeStore.LIB_NPU_GOOGLE_DISPATCH), byteArrayOf(1, 2, 3, 4))
            writeBytes(File(libDir, LiteRtLmRuntimeStore.LIB_NPU_QUALCOMM_DISPATCH), byteArrayOf(1, 2, 3, 4))
            assertTrue("google vendor dispatch found", LiteRtLmRuntimeStore.hasNpuDispatchForVendor(libDir, "google"))
            assertTrue("qualcomm vendor dispatch found", LiteRtLmRuntimeStore.hasNpuDispatchForVendor(libDir, "qualcomm"))
            assertFalse("mediatek vendor dispatch absent", LiteRtLmRuntimeStore.hasNpuDispatchForVendor(libDir, "mediatek"))
            assertEquals("installed vendor count", 2, LiteRtLmRuntimeStore.getInstalledNpuVendors(libDir).size)
        } finally {
            deleteRecursive(dir)
        }
    }

    private fun testAcceleratorSelectionAndSymlinkBridge() {
        val tensorHw = LocalAcceleratorDetector.NpuHardwareInfo(
            detected = true, vendor = "google", kind = "tpu", name = "Google Tensor TPU", socModel = "Tensor G4", nnapiAvailable = true
        )
        val qcomHw = LocalAcceleratorDetector.NpuHardwareInfo(
            detected = true, vendor = "qualcomm", kind = "hexagon", name = "Qualcomm Hexagon NPU", socModel = "SM8750", nnapiAvailable = true
        )
        val noNpuHw = LocalAcceleratorDetector.NpuHardwareInfo(
            detected = false, vendor = "unknown", kind = "none", name = "NPU", socModel = "", nnapiAvailable = false
        )

        val tensorPlan = LiteRtLmEngineHost.resolveBackendAttempts("npu", tensorHw, hasGpuLib = true, hasVendorNpuLib = true)
        assertEquals(
            "Google Tensor fallback chain",
            listOf("NPU", "GOOGLE_TENSOR_ARTISAN", "GPU", "CPU"),
            tensorPlan.map { it.jniBackendName }
        )

        val qcomPlan = LiteRtLmEngineHost.resolveBackendAttempts("npu", qcomHw, hasGpuLib = true, hasVendorNpuLib = true)
        assertEquals(
            "Qualcomm fallback chain",
            listOf("NPU", "GPU", "CPU"),
            qcomPlan.map { it.jniBackendName }
        )

        val noNpuPlan = LiteRtLmEngineHost.resolveBackendAttempts("npu", noNpuHw, hasGpuLib = true, hasVendorNpuLib = false)
        assertEquals(
            "No-NPU fallback chain skips directly to GPU -> CPU",
            listOf("GPU", "CPU"),
            noNpuPlan.map { it.jniBackendName }
        )

        val gpuHint = LocalModelFormat.parseArtifactTargetHint("qwen-gpu.litertlm", LocalModelFormat.LITERTLM)
        val gpuHintPlan = LiteRtLmEngineHost.resolveBackendAttempts("npu", qcomHw, hasGpuLib = true, hasVendorNpuLib = true, targetHint = gpuHint)
        assertEquals(
            "GPU-targeted file skips NPU even when NPU requested",
            listOf("GPU", "CPU"),
            gpuHintPlan.map { it.jniBackendName }
        )

        val cpuOnlyPlan = LiteRtLmEngineHost.resolveBackendAttempts("cpu", tensorHw, hasGpuLib = true, hasVendorNpuLib = true)
        assertEquals("explicit CPU skips NPU & GPU", listOf("CPU"), cpuOnlyPlan.map { it.jniBackendName })

        // Verify LocalAcceleratorDetector reports LiteRT NPU readiness
        val emptyProbe = LocalAcceleratorDetector.RuntimeDeviceProbeResult(
            probed = false,
            devices = emptyList(),
            hasNpuBackendLib = false,
            hasVulkanBackendLib = false,
            hasOpenClBackendLib = false
        )
        val npuJson = LocalAcceleratorDetector.buildRuntimeNpuJson(
            tensorHw, emptyProbe, "cpu", liteRtInstalled = true, liteRtNpuReady = true
        )
        assertTrue("liteRtNpuReady exposed", npuJson.optBoolean("liteRtNpuReady"))
        assertTrue("statusMessage highlights LiteRT-LM NPU", npuJson.optString("statusMessage").contains("LiteRT-LM"))

        // Verify LocalLlmManager backend reuse compatibility with GPU fallback
        assertTrue(
            "npu request compatible with gpu fallback",
            LocalLlmManager.isBackendCompatibleWithRunning("npu", "gpu", "npu")
        )
        assertTrue(
            "vulkan request compatible with LiteRT gpu backend",
            LocalLlmManager.isBackendCompatibleWithRunning("vulkan", "gpu", "vulkan")
        )

        // Verify zero-copy symlink bridge for `.litert` files
        val dir = createTempDir("litert-sym-")
        try {
            val linkDir = File(dir, "links")
            val litertWithLm = writeBytes(File(dir, "custom.litert"), makeValidLiteRtLmBytes())
            val probeLink = File(dir, "probe.link").toPath()
            val symlinksSupported = try {
                Files.createSymbolicLink(probeLink, litertWithLm.toPath())
                Files.deleteIfExists(probeLink)
                true
            } catch (_: UnsupportedOperationException) {
                false
            } catch (_: java.nio.file.FileSystemException) {
                false
            }

            val bridgedLm = LiteRtLmEngineHost.prepareModelPathForLiteRt(linkDir, litertWithLm, "local-custom-litert", LocalModelFormat.LITERT)
            val litertWithZip = writeBytes(File(dir, "bundle.litert"), makeValidZipLiteRtBytes())
            val bridgedZip = LiteRtLmEngineHost.prepareModelPathForLiteRt(linkDir, litertWithZip, "local-bundle-litert", LocalModelFormat.LITERT)
            if (symlinksSupported) {
                assertTrue("bridged .litert (LITERTLM magic) ends with .litertlm", bridgedLm.name.endsWith(".litertlm"))
                assertTrue("bridged symlink exists", bridgedLm.exists())
                assertTrue("bridged path is symbolic link (zero-copy)", Files.isSymbolicLink(bridgedLm.toPath()))

                assertTrue("bridged .litert (ZIP magic) ends with .task", bridgedZip.name.endsWith(".task"))
                assertTrue("bridged ZIP symlink is zero-copy", Files.isSymbolicLink(bridgedZip.toPath()))
            } else {
                // Non-elevated Windows JVM: prepareModelPathForLiteRt gracefully falls back to source file.
                assertEquals("fallback returns original .litert file", litertWithLm, bridgedLm)
                assertEquals("fallback returns original zip .litert file", litertWithZip, bridgedZip)
            }
        } finally {
            deleteRecursive(dir)
        }
    }

    private fun testLiteRtHttpServerTranslationAndLoopback() {
        val reqBody = JSONObject().apply {
            put("model", "litert-community--gemma-4-e2b-it-litertlm")
            put("temperature", 0.6)
            put("top_p", 0.9)
            put("max_tokens", 256)
            put("stream", true)
            put("messages", JSONArray().apply {
                put(JSONObject().put("role", "system").put("content", "You are concise."))
                put(JSONObject().put("role", "user").put("content", "Hello NPU"))
            })
            put("tools", JSONArray().apply {
                put(JSONObject().put("type", "function").put("function", JSONObject().put("name", "get_time").put("description", "Get time")))
            })
        }
        val translated = LiteRtLmHttpServer.translateOpenAiChatRequest(reqBody, 512)
        assertTrue("stream true", translated.stream)
        assertEquals("maxOutputTokens", 256, translated.maxOutputTokens)
        assertTrue("preface contains system message", translated.prefaceMessagesJson.contains("You are concise."))
        assertTrue("final message contains Hello NPU", translated.finalMessageJson.contains("Hello NPU"))
        assertTrue("tools json carries get_time", translated.toolsJson.contains("get_time"))
        assertTrue("thinking config enabled when budget > 0", translated.thinkingConfig != null)

        val parsedChunk = LiteRtLmHttpServer.parseLiteRtMessageChunk(
            """{"role":"assistant","channels":{"thought":"Step 1"},"content":[{"type":"text","text":"Hi!"}]}"""
        )
        assertEquals("parsed thinking delta", "Step 1", parsedChunk.thinkingDelta)
        assertEquals("parsed text delta", "Hi!", parsedChunk.textDelta)

        // Live loopback HTTP/1.1 test (/health, /props, /v1/models, non-streaming & streaming SSE)
        val fakeBackend = object : LiteRtLmHttpServer.InferenceBackend {
            override fun isReady(): Boolean = true
            override fun runTurn(
                prefaceMessagesJson: String,
                toolsJson: String,
                finalMessageJson: String,
                samplerConfig: SamplerConfig,
                thinkingConfig: ThinkingConfig?,
                maxOutputTokens: Int,
                cancelled: AtomicBoolean,
                listener: LiteRtLmEngineHost.StreamListener
            ) {
                listener.onMessageJson("""{"role":"assistant","channels":{"thought":"Thinking..."},"content":[]}""")
                listener.onMessageJson("""{"role":"assistant","content":[{"type":"text","text":"Hello "}]}""")
                listener.onMessageJson("""{"role":"assistant","content":[{"type":"text","text":"from NPU!"}]}""")
                listener.onDone()
            }
        }

        val server = LiteRtLmHttpServer(
            port = 0,
            modelIdProvider = { "test-litert-model" },
            contextSizeProvider = { 8192 },
            reasoningBudgetProvider = { 512 },
            backend = fakeBackend
        )
        val boundPort = server.start()
        try {
            assertTrue("server running on ephemeral loopback port", server.isRunning() && boundPort > 0)

            // GET /health
            val health = httpRequest("GET", "http://127.0.0.1:$boundPort/health", null)
            assertEquals("/health HTTP 200", 200, health.first)
            assertTrue("/health reports litert-lm", health.second.contains("litert-lm"))

            // GET /props
            val props = httpRequest("GET", "http://127.0.0.1:$boundPort/props", null)
            assertEquals("/props HTTP 200", 200, props.first)
            val propsJson = JSONObject(props.second)
            assertEquals("/props n_ctx", 8192, propsJson.getJSONObject("default_generation_settings").getInt("n_ctx"))

            // GET /v1/models
            val models = httpRequest("GET", "http://127.0.0.1:$boundPort/v1/models", null)
            assertEquals("/v1/models HTTP 200", 200, models.first)
            assertTrue("/v1/models contains model id", models.second.contains("test-litert-model"))

            // POST /v1/chat/completions (non-streaming)
            val nonStreamReq = JSONObject().apply {
                put("model", "test-litert-model")
                put("stream", false)
                put("messages", JSONArray().put(JSONObject().put("role", "user").put("content", "Hi")))
            }.toString()
            val nonStreamResp = httpRequest("POST", "http://127.0.0.1:$boundPort/v1/chat/completions", nonStreamReq)
            assertEquals("non-stream HTTP 200", 200, nonStreamResp.first)
            val nsJson = JSONObject(nonStreamResp.second)
            val nsMsg = nsJson.getJSONArray("choices").getJSONObject(0).getJSONObject("message")
            assertEquals("non-stream content", "Hello from NPU!", nsMsg.getString("content"))
            assertEquals("non-stream reasoning_content", "Thinking...", nsMsg.getString("reasoning_content"))

            // POST /v1/chat/completions (streaming SSE)
            val streamReq = JSONObject().apply {
                put("model", "test-litert-model")
                put("stream", true)
                put("messages", JSONArray().put(JSONObject().put("role", "user").put("content", "Hi")))
            }.toString()
            val streamResp = httpRequest("POST", "http://127.0.0.1:$boundPort/v1/chat/completions", streamReq)
            assertEquals("stream HTTP 200", 200, streamResp.first)
            assertTrue("SSE contains reasoning_content", streamResp.second.contains("Thinking..."))
            assertTrue("SSE contains Hello ", streamResp.second.contains("Hello "))
            assertTrue("SSE contains from NPU!", streamResp.second.contains("from NPU!"))
            assertTrue("SSE ends with [DONE]", streamResp.second.contains("data: [DONE]"))
        } finally {
            server.stop()
            assertFalse("server stopped cleanly", server.isRunning())
        }
    }

    private fun httpRequest(method: String, urlStr: String, body: String?): Pair<Int, String> {
        val conn = URL(urlStr).openConnection() as HttpURLConnection
        try {
            conn.requestMethod = method
            conn.connectTimeout = 3000
            conn.readTimeout = 5000
            conn.setRequestProperty("Connection", "close")
            if (body != null) {
                conn.doOutput = true
                conn.setRequestProperty("Content-Type", "application/json")
                conn.outputStream.use { it.write(body.toByteArray(StandardCharsets.UTF_8)) }
            }
            val code = conn.responseCode
            val stream = if (code in 200..299) conn.inputStream else (conn.errorStream ?: conn.inputStream)
            val text = BufferedReader(InputStreamReader(stream, StandardCharsets.UTF_8)).use { it.readText() }
            return Pair(code, text)
        } finally {
            conn.disconnect()
        }
    }

    private fun testExternalStorageOpeningScanAndCriticalDeletionSafety() {
        // 1. SAF Document ID path resolution & traversal defense
        assertEquals(
            "primary docId resolves to internal storage",
            "/storage/emulated/0/Download/gemma.litertlm",
            DocumentsContractHelper.resolveDocumentIdForAuthority(
                "com.android.externalstorage.documents",
                "primary:Download/gemma.litertlm",
                "/storage/emulated/0"
            )
        )
        assertEquals(
            "home docId resolves under Documents",
            "/storage/emulated/0/Documents/models/qwen.gguf",
            DocumentsContractHelper.resolveDocumentIdForAuthority(
                "com.android.externalstorage.documents",
                "home:models/qwen.gguf",
                "/storage/emulated/0"
            )
        )
        assertEquals(
            "downloads raw: docId resolves",
            "/storage/emulated/0/Download/m.litert",
            DocumentsContractHelper.resolveDocumentIdForAuthority(
                "com.android.providers.downloads.documents",
                "raw:/storage/emulated/0/Download/m.litert",
                "/storage/emulated/0"
            )
        )
        assertEquals(
            "reject traversal in SAF docId",
            null,
            DocumentsContractHelper.resolveDocumentIdForAuthority(
                "com.android.externalstorage.documents",
                "primary:../data/user/0/com.paragrav/files/secret.litertlm",
                "/storage/emulated/0"
            )
        )

        // 2. Simulated app private dir + simulated /storage/emulated/0 external storage dir
        val rootDir = createTempDir("paragrav-ext-storage-")
        try {
            val appDataDir = File(rootDir, "app_data").apply { mkdirs() }
            val filesDir = File(appDataDir, "files").apply { mkdirs() }
            val extStorage = File(rootDir, "emulated_0").apply { mkdirs() }
            val downloadDir = File(extStorage, "Download").apply { mkdirs() }
            val modelsSubDir = File(extStorage, "Models").apply { mkdirs() }
            val hiddenDir = File(extStorage, "Download/.hidden").apply { mkdirs() }

            val extLiteRtLmBytes = makeValidLiteRtLmBytes("USER_GEMMA_ORIGINAL")
            val extLiteRtBytes = makeValidZipLiteRtBytes()
            val extGgufBytes = makeValidGgufBytes("USER_QWEN_ORIGINAL")

            val extLiteRtLm = writeBytes(File(downloadDir, "gemma-4-E2B-it_Google_Tensor_G5.litertlm"), extLiteRtLmBytes)
            val extLiteRt = writeBytes(File(modelsSubDir, "custom-npu.litert"), extLiteRtBytes)
            val extGguf = writeBytes(File(downloadDir, "Qwen3-1.7B-Q4_K_M.gguf"), extGgufBytes)
            val extCorrupt = writeBytes(File(downloadDir, "corrupt.litertlm"), "NOT_VALID_DATA_123456".toByteArray(StandardCharsets.US_ASCII))
            val extUnsupported = writeBytes(File(downloadDir, "notes.txt"), "hello world".toByteArray(StandardCharsets.US_ASCII))
            writeBytes(File(hiddenDir, "secret.gguf"), makeValidGgufBytes("HIDDEN"))
            val outsideFile = writeBytes(File(rootDir, "outside.litertlm"), makeValidLiteRtLmBytes("OUTSIDE"))

            // Scan finds valid .litertlm, .litert, .gguf (ignores corrupt, unsupported, hidden)
            val scanBefore = LocalModelStore.scanExternalStorageForModelsInternal(
                baseStorageDir = extStorage,
                registeredCanonicalPaths = emptySet(),
                totalRamMb = 12288,
                availRamMb = 8192,
                freeStorageMb = 40000
            )
            assertTrue("scan ok", scanBefore.optBoolean("ok"))
            val scannedFiles = scanBefore.optJSONArray("files")!!
            assertEquals("scan found exactly 3 valid external models", 3, scannedFiles.length())
            assertFalse("first scanned item not yet added", scannedFiles.getJSONObject(0).optBoolean("alreadyAdded"))

            // Register all 3 zero-copy from external storage
            val reg1 = LocalModelStore.registerExternalModelFileInternal(
                filesDir, appDataDir, listOf(extStorage), 12288, extLiteRtLm.absolutePath
            )
            assertTrue("register .litertlm ok", reg1.optBoolean("ok"))
            assertTrue("register .litertlm zero-copy", reg1.optBoolean("linkedZeroCopy"))
            val id1 = reg1.getString("modelId")
            assertEquals("record1 source is local_storage", LocalModelStore.SOURCE_LOCAL_STORAGE, reg1.getJSONObject("model").getString("source"))
            assertFalse("record1 managedFile is false", reg1.getJSONObject("model").getBoolean("managedFile"))
            assertEquals("record1 format litertlm", "litertlm", reg1.getJSONObject("model").getString("format"))

            val reg2 = LocalModelStore.registerExternalModelFileInternal(
                filesDir, appDataDir, listOf(extStorage), 12288, extLiteRt.absolutePath
            )
            assertTrue("register .litert ok", reg2.optBoolean("ok"))
            val id2 = reg2.getString("modelId")
            assertEquals("record2 format litert", "litert", reg2.getJSONObject("model").getString("format"))

            val reg3 = LocalModelStore.registerExternalModelFileInternal(
                filesDir, appDataDir, listOf(extStorage), 12288, extGguf.absolutePath
            )
            assertTrue("register .gguf ok", reg3.optBoolean("ok"))
            val id3 = reg3.getString("modelId")
            assertEquals("record3 format gguf", "gguf", reg3.getJSONObject("model").getString("format"))

            // Verify zero-copy: NO files were duplicated into app-private local_models/
            val managedList = LocalModelStore.getModelsDir(filesDir).listFiles() ?: emptyArray()
            assertEquals("zero-copy: local_models/ has 0 duplicated files", 0, managedList.size)

            // Reject invalid / unsafe external paths
            assertFalse(
                "reject corrupt header",
                LocalModelStore.registerExternalModelFileInternal(
                    filesDir, appDataDir, listOf(extStorage), 12288, extCorrupt.absolutePath
                ).optBoolean("ok")
            )
            assertFalse(
                "reject unsupported extension",
                LocalModelStore.registerExternalModelFileInternal(
                    filesDir, appDataDir, listOf(extStorage), 12288, extUnsupported.absolutePath
                ).optBoolean("ok")
            )
            assertFalse(
                "reject file outside allowed external storage root",
                LocalModelStore.registerExternalModelFileInternal(
                    filesDir, appDataDir, listOf(extStorage), 12288, outsideFile.absolutePath
                ).optBoolean("ok")
            )

            // Verify all 3 appear in getDownloadedModels and sync into AiModelManager profile
            val registered = LocalModelStore.getDownloadedModels(filesDir, 12288)
            assertEquals("3 external models registered", 3, registered.length())
            val syncedCfg = LocalLlmManager.buildProfileConfig(
                JSONObject(),
                LocalModelStore.loadConfig(filesDir, 12288),
                registered,
                8192
            )
            val syncedModels = syncedCfg.getJSONArray("profiles").getJSONObject(0).getJSONArray("models")
            assertEquals("all 3 external models synced to local-huggingface profile", 3, syncedModels.length())

            // Create a temporary .litert symlink under litert_runtime/links/ to confirm cleanup never deletes target
            val linkDir = File(LiteRtLmRuntimeStore.getRuntimeDir(filesDir), "links")
            val symProbe = File(rootDir, "probe-ext.link").toPath()
            val symlinksSupported = try {
                Files.createSymbolicLink(symProbe, extLiteRt.toPath())
                Files.deleteIfExists(symProbe)
                true
            } catch (_: UnsupportedOperationException) {
                false
            } catch (_: java.nio.file.FileSystemException) {
                false
            }
            val sym = LiteRtLmEngineHost.prepareModelPathForLiteRt(linkDir, extLiteRt, id2, LocalModelFormat.LITERT)
            if (symlinksSupported) {
                assertTrue("symlink created for .litert", Files.isSymbolicLink(sym.toPath()))
            } else {
                assertEquals("fallback returns original external .litert file", extLiteRt, sym)
            }

            // CRITICAL SAFETY TEST: deleting externally linked models MUST NEVER delete original user files!
            for ((modelId, origFile, origBytes) in listOf(
                Triple(id1, extLiteRtLm, extLiteRtLmBytes),
                Triple(id2, extLiteRt, extLiteRtBytes),
                Triple(id3, extGguf, extGgufBytes)
            )) {
                val delRes = LocalModelStore.deleteModelDetailed(filesDir, modelId, 12288)
                assertTrue("delete external $modelId ok", delRes.ok)
                assertTrue("delete external $modelId removed from registry", delRes.removedFromRegistry)
                assertFalse("delete external $modelId did NOT delete managed file", delRes.deletedManagedFile)
                assertTrue("delete external $modelId preserved external file", delRes.preservedExternalFile)
                assertTrue("CRITICAL: original file STILL EXISTS: ${origFile.name}", origFile.isFile)
                assertTrue("CRITICAL: original file bytes UNTOUCHED: ${origFile.name}", origFile.readBytes().contentEquals(origBytes))
            }
            if (symlinksSupported) {
                assertFalse("temporary .litert symlink cleaned up", Files.exists(sym.toPath()))
            } else {
                assertTrue("external .litert file preserved after registry removal", extLiteRt.isFile)
            }
            assertEquals("registry empty after removing all 3 external models", 0, LocalModelStore.getDownloadedModels(filesDir, 12288).length())

            // Contrast test: deleting an app-managed downloaded file DOES delete the managed file inside local_models/
            val managedId = LocalModelStore.makeLocalModelId("litert-community/Qwen3-0.6B", "Qwen3-0.6B.litertlm")
            val managedFile = LocalModelStore.getModelFile(filesDir, managedId, LocalModelFormat.LITERTLM)
            writeBytes(managedFile, makeValidLiteRtLmBytes("MANAGED_COPY"))
            val managedRec = JSONObject().apply {
                put("id", managedId)
                put("repoId", "litert-community/Qwen3-0.6B")
                put("filename", "Qwen3-0.6B.litertlm")
                put("displayName", "Qwen3 0.6B")
                put("source", LocalModelStore.SOURCE_HUGGINGFACE)
                put("managedFile", true)
                put("format", "litertlm")
                put("sizeBytes", managedFile.length())
            }
            LocalModelStore.upsertDownloadedModel(filesDir, managedRec, 12288)
            assertEquals("1 managed model registered", 1, LocalModelStore.getDownloadedModels(filesDir, 12288).length())

            val delManaged = LocalModelStore.deleteModelDetailed(filesDir, managedId, 12288)
            assertTrue("delete managed ok", delManaged.ok)
            assertTrue("delete managed removed file", delManaged.deletedManagedFile)
            assertFalse("delete managed preservedExternalFile=false", delManaged.preservedExternalFile)
            assertFalse("managed file deleted from local_models/", managedFile.exists())
        } finally {
            deleteRecursive(rootDir)
        }
    }

    private fun testConcurrentUnloadCancelLifecycleAndHttpReuse() {
        // 1. Verify LiteRtLmJniException extends RuntimeException (parity with official 0.20.1 AAR)
        assertTrue(
            "LiteRtLmJniException extends RuntimeException",
            RuntimeException::class.java.isAssignableFrom(LiteRtLmJniException::class.java)
        )

        // 2. Concurrent unloadModel() during active runConversationTurn() MUST cancel conversation,
        //    delete conversation first, and NEVER call deleteEngine before deleteConversation or
        //    call cancelConversation on a freed handle!
        val events = Collections.synchronizedList(ArrayList<String>())
        val convDeleted = AtomicBoolean(false)
        val cancelOnFreed = AtomicBoolean(false)
        val deleteEngineBeforeConv = AtomicBoolean(false)
        val turnStarted = CountDownLatch(1)
        val cancelSignalled = CountDownLatch(1)
        val turnDone = CountDownLatch(1)

        val mockOps = object : LiteRtLmEngineHost.NativeOps {
            override fun deleteEngine(enginePointer: Long) {
                if (!convDeleted.get()) {
                    deleteEngineBeforeConv.set(true)
                }
                events.add("deleteEngine:$enginePointer")
            }

            override fun createConversation(
                enginePointer: Long,
                samplerConfig: SamplerConfig,
                prefaceMessagesJson: String,
                toolsJson: String,
                maxOutputTokens: Int,
                thinkingConfig: ThinkingConfig?
            ): Long {
                events.add("createConv:$enginePointer")
                return 2001L
            }

            override fun sendMessageAsync(
                conversationPointer: Long,
                finalMessageJson: String,
                callback: LiteRtLmJni.JniMessageCallback,
                maxOutputTokens: Int,
                thinkingConfig: ThinkingConfig?
            ) {
                Thread({
                    turnStarted.countDown()
                    cancelSignalled.await(5, TimeUnit.SECONDS)
                    Thread.sleep(40L) // simulate native worker unwinding after cancel
                    callback.onError(1, "CANCELLED")
                }, "FakeLiteRtNativeWorker").apply { isDaemon = true }.start()
            }

            override fun cancelConversation(conversationPointer: Long) {
                if (convDeleted.get()) {
                    cancelOnFreed.set(true)
                }
                events.add("cancelConv:$conversationPointer")
                cancelSignalled.countDown()
            }

            override fun deleteConversation(conversationPointer: Long) {
                convDeleted.set(true)
                events.add("deleteConv:$conversationPointer")
            }
        }

        try {
            LiteRtLmEngineHost.installEngineHandleForTest(1001L, mockOps)
            val turnThread = Thread({
                LiteRtLmEngineHost.runConversationTurn(
                    prefaceMessagesJson = "[]",
                    toolsJson = "[]",
                    finalMessageJson = """{"role":"user","content":[{"type":"text","text":"hi"}]}""",
                    samplerConfig = SamplerConfig(),
                    thinkingConfig = null,
                    maxOutputTokens = 64,
                    cancelled = AtomicBoolean(false),
                    listener = object : LiteRtLmEngineHost.StreamListener {
                        override fun onMessageJson(messageJson: String) {}
                        override fun onDone() {}
                        override fun onError(message: String) {}
                    }
                )
                turnDone.countDown()
            }, "TestInferenceTurn").apply { isDaemon = true }
            turnThread.start()

            assertTrue("inference turn entered native sendMessageAsync", turnStarted.await(5, TimeUnit.SECONDS))

            // Concurrent cancel spammer racing unloadModel()
            val cancelSpammer = Thread({
                for (i in 0 until 25) {
                    LiteRtLmEngineHost.cancelActiveInference()
                    Thread.sleep(2L)
                }
            }, "TestCancelSpammer").apply { isDaemon = true }
            cancelSpammer.start()

            // Unload while turn is actively running
            LiteRtLmEngineHost.unloadModel()
            cancelSpammer.join(3000L)
            assertTrue("turn completed cleanly", turnDone.await(5, TimeUnit.SECONDS))

            assertFalse("CRITICAL: deleteEngine never ran before deleteConversation", deleteEngineBeforeConv.get())
            assertFalse("CRITICAL: cancelConversation never ran on freed conversation handle", cancelOnFreed.get())
            val idxDeleteConv = events.indexOf("deleteConv:2001")
            val idxDeleteEng = events.indexOf("deleteEngine:1001")
            assertTrue("deleteConv recorded", idxDeleteConv >= 0)
            assertTrue("deleteEngine recorded", idxDeleteEng >= 0)
            assertTrue("deleteConv strictly precedes deleteEngine", idxDeleteConv < idxDeleteEng)

            // 3. Interrupted worker thread during latch.await() cancels + drains + deletes cleanly
            val intEvents = Collections.synchronizedList(ArrayList<String>())
            val intStarted = CountDownLatch(1)
            val intCancelCalled = CountDownLatch(1)
            val intFinished = CountDownLatch(1)
            val intOps = object : LiteRtLmEngineHost.NativeOps {
                override fun deleteEngine(enginePointer: Long) { intEvents.add("deleteEngine") }
                override fun createConversation(
                    enginePointer: Long,
                    samplerConfig: SamplerConfig,
                    prefaceMessagesJson: String,
                    toolsJson: String,
                    maxOutputTokens: Int,
                    thinkingConfig: ThinkingConfig?
                ): Long = 3001L
                override fun sendMessageAsync(
                    conversationPointer: Long,
                    finalMessageJson: String,
                    callback: LiteRtLmJni.JniMessageCallback,
                    maxOutputTokens: Int,
                    thinkingConfig: ThinkingConfig?
                ) {
                    Thread({
                        intStarted.countDown()
                        intCancelCalled.await(5, TimeUnit.SECONDS)
                        callback.onDone()
                    }, "FakeLiteRtIntWorker").apply { isDaemon = true }.start()
                }
                override fun cancelConversation(conversationPointer: Long) {
                    intEvents.add("cancelConv:$conversationPointer")
                    intCancelCalled.countDown()
                }
                override fun deleteConversation(conversationPointer: Long) {
                    intEvents.add("deleteConv:$conversationPointer")
                }
            }
            LiteRtLmEngineHost.installEngineHandleForTest(1002L, intOps)
            val intErr = ArrayList<String>()
            val worker = Thread({
                LiteRtLmEngineHost.runConversationTurn(
                    prefaceMessagesJson = "[]",
                    toolsJson = "[]",
                    finalMessageJson = """{"role":"user","content":[{"type":"text","text":"hi"}]}""",
                    samplerConfig = SamplerConfig(),
                    thinkingConfig = null,
                    maxOutputTokens = 64,
                    cancelled = AtomicBoolean(false),
                    listener = object : LiteRtLmEngineHost.StreamListener {
                        override fun onMessageJson(messageJson: String) {}
                        override fun onDone() {}
                        override fun onError(message: String) { intErr.add(message) }
                    }
                )
                intFinished.countDown()
            }, "TestInterruptTurn").apply { isDaemon = true }
            worker.start()
            assertTrue("interrupt turn started", intStarted.await(5, TimeUnit.SECONDS))
            worker.interrupt()
            assertTrue("interrupt turn unwound cleanly", intFinished.await(5, TimeUnit.SECONDS))
            assertTrue("interrupt triggered cancelConv", intEvents.contains("cancelConv:3001"))
            assertTrue("interrupt triggered deleteConv", intEvents.contains("deleteConv:3001"))
            assertTrue("cancelConv preceded deleteConv on interrupt", intEvents.indexOf("cancelConv:3001") < intEvents.indexOf("deleteConv:3001"))
            assertTrue("listener notified of interruption", intErr.any { it.contains("interrupted", ignoreCase = true) })
        } finally {
            LiteRtLmEngineHost.resetForTest()
        }

        // 4. LiteRtLmHttpServer rapid restart on exact same port (SO_REUSEADDR) + synchronized SSE close
        val lateChunkBackend = object : LiteRtLmHttpServer.InferenceBackend {
            override fun isReady(): Boolean = true
            override fun runTurn(
                prefaceMessagesJson: String,
                toolsJson: String,
                finalMessageJson: String,
                samplerConfig: SamplerConfig,
                thinkingConfig: ThinkingConfig?,
                maxOutputTokens: Int,
                cancelled: AtomicBoolean,
                listener: LiteRtLmEngineHost.StreamListener
            ) {
                listener.onMessageJson("""{"role":"assistant","content":[{"type":"text","text":"First"}]}""")
                listener.onDone()
                // Attempt late frame after onDone — MUST be ignored and never corrupt/follow [DONE]
                listener.onMessageJson("""{"role":"assistant","content":[{"type":"text","text":"LATE_STALE_FRAME"}]}""")
            }
        }
        // Retry once on external ephemeral-port steal between stop() and rebind() on shared CI runners.
        var lastBindErr: java.net.BindException? = null
        var reboundOk = false
        for (attempt in 1..2) {
            val srv1 = LiteRtLmHttpServer(0, { "m1" }, { 4096 }, { 0 }, lateChunkBackend)
            val samePort = srv1.start()
            try {
                val streamReq = JSONObject().apply {
                    put("model", "m1")
                    put("stream", true)
                    put("messages", JSONArray().put(JSONObject().put("role", "user").put("content", "Hi")))
                }.toString()
                val sseResp = httpRequest("POST", "http://127.0.0.1:$samePort/v1/chat/completions", streamReq)
                assertEquals("SSE HTTP 200", 200, sseResp.first)
                assertTrue("SSE received First", sseResp.second.contains("First"))
                assertTrue("SSE ends with [DONE]", sseResp.second.trimEnd().endsWith("data: [DONE]"))
                assertFalse("late frame after onDone suppressed", sseResp.second.contains("LATE_STALE_FRAME"))
            } finally {
                srv1.stop()
            }

            // Immediately rebind the exact same port (verifies SO_REUSEADDR works after active connection)
            val srv2 = LiteRtLmHttpServer(samePort, { "m2" }, { 4096 }, { 0 }, lateChunkBackend)
            try {
                val reboundPort = srv2.start()
                assertEquals("rapid restart rebound exact same port", samePort, reboundPort)
                val health = httpRequest("GET", "http://127.0.0.1:$samePort/health", null)
                assertEquals("rebound server /health 200", 200, health.first)
                reboundOk = true
                break
            } catch (e: java.net.BindException) {
                lastBindErr = e
            } finally {
                srv2.stop()
            }
        }
        if (!reboundOk && lastBindErr != null) throw lastBindErr
    }

    @Test
    fun runSuite() {
        passed = 0
        testFormatParsingAndHeaders()
        testMultiFormatHuggingFaceCatalog()
        testLiteRtRuntimeStoreSecurityAndExtraction()
        testAcceleratorSelectionAndSymlinkBridge()
        testLiteRtHttpServerTranslationAndLoopback()
        testExternalStorageOpeningScanAndCriticalDeletionSafety()
        testConcurrentUnloadCancelLifecycleAndHttpReuse()
        println("LiteRtLocalAiTest: ALL $passed ASSERTIONS PASSED")
    }

    companion object {
        @JvmStatic
        fun main(args: Array<String>) {
            LiteRtLocalAiTest().runSuite()
        }
    }
}

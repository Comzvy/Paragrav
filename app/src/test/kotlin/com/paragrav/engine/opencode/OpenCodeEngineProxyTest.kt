package com.paragrav.engine.opencode

import org.json.JSONArray
import org.json.JSONObject
import org.junit.Test
import java.nio.ByteBuffer
import java.nio.ByteOrder

class OpenCodeEngineProxyTest {

    private var passed = 0
    private fun assertTrue(label: String, cond: Boolean) {
        if (!cond) throw AssertionError("$label: expected true")
        passed++
    }
    private fun assertFalse(label: String, cond: Boolean) {
        if (cond) throw AssertionError("$label: expected false")
        passed++
    }

    private fun buildMinimalElf64(interp: String): ByteArray {
        val interpBytes = (interp + "\u0000").toByteArray(Charsets.UTF_8)
        val buf = ByteArray(256)
        val bb = ByteBuffer.wrap(buf).order(ByteOrder.LITTLE_ENDIAN)
        buf[0] = 0x7f; buf[1] = 'E'.code.toByte(); buf[2] = 'L'.code.toByte(); buf[3] = 'F'.code.toByte()
        buf[4] = 2; buf[5] = 1
        bb.putShort(16, 3)    // ET_DYN
        bb.putShort(18, 183)  // EM_AARCH64
        bb.putLong(32, 64L)   // e_phoff
        bb.putShort(54, 56)   // e_phentsize
        bb.putShort(56, 1)    // e_phnum
        // PT_INTERP at offset 64 pointing to offset 128
        bb.putInt(64, 3)
        bb.putLong(64 + 8, 128L)
        bb.putLong(64 + 32, interpBytes.size.toLong())
        System.arraycopy(interpBytes, 0, buf, 128, interpBytes.size)
        return buf
    }

    @Test
    fun runSuite() {
        passed = 0
        // URL host allowlist validation
        assertTrue("api.github.com allowed", OpenCodeInstaller.isAllowedUrl("https://api.github.com/repos/anomalyco/opencode/releases/latest"))
        assertTrue("github.com allowed", OpenCodeInstaller.isAllowedUrl("https://github.com/anomalyco/opencode/releases/download/v1/opencode-linux-arm64.tar.gz"))
        assertTrue("release-assets allowed", OpenCodeInstaller.isAllowedUrl("https://release-assets.githubusercontent.com/github-production-release-asset/x"))
        assertTrue("objects.githubusercontent allowed", OpenCodeInstaller.isAllowedUrl("https://objects.githubusercontent.com/foo/bar.tar.gz"))

        assertFalse("http rejected", OpenCodeInstaller.isAllowedUrl("http://github.com/anomalyco/opencode"))
        assertFalse("lookalike rejected", OpenCodeInstaller.isAllowedUrl("https://api.github.com.evil.com/opencode"))
        assertFalse("arbitrary host rejected", OpenCodeInstaller.isAllowedUrl("https://evil.example/opencode.tar.gz"))
        assertFalse("empty rejected", OpenCodeInstaller.isAllowedUrl(""))
        assertFalse("blank rejected", OpenCodeInstaller.isAllowedUrl("   "))

        // Asset selection MUST skip musl even when musl appears alphabetically first (v2.6.7 regression)
        val mixedAssets = JSONArray().apply {
            put(JSONObject().apply {
                put("name", "opencode-desktop-linux-arm64.AppImage")
                put("browser_download_url", "https://github.com/anomalyco/opencode/releases/download/v2.6.7/opencode-desktop-linux-arm64.AppImage")
            })
            put(JSONObject().apply {
                put("name", "opencode-linux-arm64-musl.tar.gz")
                put("browser_download_url", "https://github.com/anomalyco/opencode/releases/download/v2.6.7/opencode-linux-arm64-musl.tar.gz")
                put("digest", "sha256:5395ecbc685f6ead39d783c8fbb9cbdd0fbbd09b6435283e1ca7cb15f96074cc")
            })
            put(JSONObject().apply {
                put("name", "opencode-linux-arm64.tar.gz")
                put("browser_download_url", "https://github.com/anomalyco/opencode/releases/download/v2.6.7/opencode-linux-arm64.tar.gz")
                put("digest", "sha256:0dfa90d9c80b232d017b6d14432306e47ed491eb9e99efdf2a8c2b4e261ee184")
            })
        }
        val selected = OpenCodeInstaller.selectLinuxArm64Asset(mixedAssets)
        assertTrue("selects glibc tar.gz over musl", selected != null && selected.downloadUrl.endsWith("/opencode-linux-arm64.tar.gz"))
        assertTrue("preserves glibc sha256", selected != null && selected.expectedSha == "0dfa90d9c80b232d017b6d14432306e47ed491eb9e99efdf2a8c2b4e261ee184")
        assertFalse("blank SHA-256 is rejected", OpenCodeInstaller.sha256Required(""))
        assertFalse("missing SHA-256 is rejected", OpenCodeInstaller.sha256Required(null))
        assertTrue("present SHA-256 is accepted", OpenCodeInstaller.sha256Required("0dfa90d9c80b232d017b6d14432306e47ed491eb9e99efdf2a8c2b4e261ee184"))

        val muslOnlyAssets = JSONArray().apply {
            put(JSONObject().apply {
                put("name", "opencode-linux-arm64-musl.tar.gz")
                put("browser_download_url", "https://github.com/anomalyco/opencode/releases/download/v2.6.7/opencode-linux-arm64-musl.tar.gz")
            })
        }
        assertTrue("rejects musl-only release", OpenCodeInstaller.selectLinuxArm64Asset(muslOnlyAssets) == null)

        // ELF probe distinguishes MUSL vs GLIBC vs BIONIC
        val muslProbe = OpenCodeElfProbe.probeBytes(buildMinimalElf64("/lib/ld-musl-aarch64.so.1"))
        assertTrue("detects MUSL interp", muslProbe.kind == OpenCodeElfProbe.ElfKind.MUSL)
        val glibcProbe = OpenCodeElfProbe.probeBytes(buildMinimalElf64("/lib/ld-linux-aarch64.so.1"))
        assertTrue("detects GLIBC interp", glibcProbe.kind == OpenCodeElfProbe.ElfKind.GLIBC)
        val bionicProbe = OpenCodeElfProbe.probeBytes(buildMinimalElf64("/system/bin/linker64"))
        assertTrue("detects BIONIC interp", bionicProbe.kind == OpenCodeElfProbe.ElfKind.BIONIC)

        // Readiness probe rejects OpenCode v2 HTML SPA fallback
        assertTrue("accepts 200 application/json", OpenCodeSupervisor.isReadyJsonResponse(200, "application/json; charset=utf-8"))
        assertFalse("rejects 200 text/html", OpenCodeSupervisor.isReadyJsonResponse(200, "text/html; charset=utf-8"))
        assertFalse("rejects 503 application/json", OpenCodeSupervisor.isReadyJsonResponse(503, "application/json"))

        // OpenCodeSupervisor.buildCommand loader resolution
        val tmpDir = java.nio.file.Files.createTempDirectory("oc-sup-test").toFile()
        try {
            val binDir = java.io.File(tmpDir, "bin").apply { mkdirs() }
            val libDir = java.io.File(tmpDir, "lib").apply { mkdirs() }
            val ocBin = java.io.File(tmpDir, "opencode").apply { writeBytes(ByteArray(4)) }

            // Fail-fast when MUSL binary passed to buildCommand
            var muslThrew = false
            try {
                OpenCodeSupervisor.buildCommand(ocBin, OpenCodeElfProbe.ElfKind.MUSL, 45273, binDir, libDir)
            } catch (_: IllegalStateException) {
                muslThrew = true
            }
            assertTrue("MUSL binary throws in buildCommand", muslThrew)

            // Fail-fast when GLIBC binary has no loader
            var threw = false
            try {
                OpenCodeSupervisor.buildCommand(ocBin, OpenCodeElfProbe.ElfKind.GLIBC, 45273, binDir, libDir)
            } catch (_: IllegalStateException) {
                threw = true
            }
            assertTrue("missing glibc loader throws", threw)

            // Uses libloader.so + --preload liblse_compat.so when present
            val libLoader = java.io.File(binDir, "libloader.so").apply { writeBytes(ByteArray(4)) }
            val lse = java.io.File(libDir, "liblse_compat.so").apply { writeBytes(ByteArray(4)) }
            val cmd = OpenCodeSupervisor.buildCommand(ocBin, OpenCodeElfProbe.ElfKind.GLIBC, 45273, binDir, libDir)
            assertTrue("uses libloader.so", cmd[0] == libLoader.absolutePath)
            assertTrue("passes --library-path", cmd.contains("--library-path") && cmd.contains(libDir.absolutePath))
            assertTrue("preloads liblse_compat.so", cmd.contains("--preload") && cmd.contains(lse.absolutePath))
            assertTrue("contains serve args", cmd.contains("serve") && cmd.contains("45273"))

            // Fallback to ld-linux-aarch64.so.1 when libloader.so absent
            libLoader.delete()
            val ldFallback = java.io.File(binDir, "ld-linux-aarch64.so.1").apply { writeBytes(ByteArray(4)) }
            val fbCmd = OpenCodeSupervisor.buildCommand(ocBin, OpenCodeElfProbe.ElfKind.GLIBC, 45274, binDir, libDir)
            assertTrue("falls back to ld-linux-aarch64.so.1", fbCmd[0] == ldFallback.absolutePath)

            // Static & Bionic run directly
            val staticCmd = OpenCodeSupervisor.buildCommand(ocBin, OpenCodeElfProbe.ElfKind.STATIC, 45273, binDir, libDir)
            assertTrue("static runs binary directly", staticCmd[0] == ocBin.absolutePath)
            val bionicCmd = OpenCodeSupervisor.buildCommand(ocBin, OpenCodeElfProbe.ElfKind.BIONIC, 45273, binDir, libDir)
            assertTrue("bionic runs binary directly", bionicCmd[0] == ocBin.absolutePath)
        } finally {
            tmpDir.deleteRecursively()
        }

        // Boot script injection for OpenCode native v2 SPA
        val bootObj = org.json.JSONObject().put("activeEngine", "opencode").put("hostTheme", "dark")
        val injectedHead = OpenCodeEngineProxy.injectBootIntoHtml(
            "<!doctype html><html><head><title>OpenCode</title></head><body><div id=\"root\"></div></body></html>",
            bootObj
        )
        assertTrue(
            "boot JSON injected before </head>",
            injectedHead.contains("window.__PARAGRAV_OC_BOOT__=") &&
                injectedHead.contains("<script src=\"/__oc_android_boot.js\"></script></head>")
        )
        val injectedOpenHead = OpenCodeEngineProxy.injectBootIntoHtml(
            "<html><HEAD><meta charset=\"utf-8\"><body></body></html>",
            bootObj
        )
        assertTrue(
            "boot script injected after <head> when </head> missing",
            injectedOpenHead.startsWith("<html><HEAD><script>window.__PARAGRAV_OC_BOOT__=")
        )

        // Chunked SSE decoding MUST flush after every chunk (prevents AI responses stalling at "Working")
        val chunkedPayload = "10\r\ndata: hello sse\n\r\n10\r\ndata: world sse\n\r\n0\r\n\r\n"
            .toByteArray(Charsets.UTF_8)
        var flushCount = 0
        val baos = java.io.ByteArrayOutputStream()
        val countingOut = object : java.io.OutputStream() {
            override fun write(b: Int) { baos.write(b) }
            override fun write(b: ByteArray, off: Int, len: Int) { baos.write(b, off, len) }
            override fun flush() { flushCount++ }
        }
        OpenCodeEngineProxy.copyChunkedDecoded(
            java.io.ByteArrayInputStream(chunkedPayload),
            countingOut,
            flushPerChunk = true
        )
        assertTrue(
            "copyChunkedDecoded decodes both SSE chunks",
            baos.toString("UTF-8") == "data: hello sse\ndata: world sse\n"
        )
        assertTrue(
            "copyChunkedDecoded flushes per chunk (count=$flushCount)",
            flushCount >= 2
        )

        println("OpenCodeEngineProxyTest: ALL $passed ASSERTIONS PASSED")
    }

    companion object {
        @JvmStatic fun main(args: Array<String>) { OpenCodeEngineProxyTest().runSuite() }
    }
}

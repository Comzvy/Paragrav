package com.paragrav.engine.opencode

import org.junit.Test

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

        // OpenCodeSupervisor.buildCommand loader resolution
        val tmpDir = java.nio.file.Files.createTempDirectory("oc-sup-test").toFile()
        try {
            val binDir = java.io.File(tmpDir, "bin").apply { mkdirs() }
            val libDir = java.io.File(tmpDir, "lib").apply { mkdirs() }
            val ocBin = java.io.File(tmpDir, "opencode").apply { writeBytes(ByteArray(4)) }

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

        println("OpenCodeEngineProxyTest: ALL $passed ASSERTIONS PASSED")
    }

    companion object {
        @JvmStatic fun main(args: Array<String>) { OpenCodeEngineProxyTest().runSuite() }
    }
}

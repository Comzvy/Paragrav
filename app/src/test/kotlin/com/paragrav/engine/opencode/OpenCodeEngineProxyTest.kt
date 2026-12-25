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

        println("OpenCodeEngineProxyTest: ALL $passed ASSERTIONS PASSED")
    }

    companion object {
        @JvmStatic fun main(args: Array<String>) { OpenCodeEngineProxyTest().runSuite() }
    }
}

package com.paragrav.update

import com.paragrav.runtime.RuntimeConfig
import com.paragrav.runtime.RuntimePaths
import org.junit.Test
import java.io.File
import java.nio.file.Files

class CoreUpdateManagerTest {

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

    @Test
    fun runSuite() {
        // 1. GitHub URL allowlist
        assertTrue("github.com allowed", CoreUpdateManager.isAllowedGitHubUrl("https://github.com/Comzvy/Paragrav/releases/download/v1.1.1/Paragrav-core-v2.43.0-arm64.tar.gz"))
        assertTrue("api.github.com allowed", CoreUpdateManager.isAllowedGitHubUrl("https://api.github.com/repos/Comzvy/Paragrav/releases"))
        assertTrue("objects.githubusercontent.com allowed", CoreUpdateManager.isAllowedGitHubUrl("https://objects.githubusercontent.com/abc/def"))
        assertFalse("http rejected", CoreUpdateManager.isAllowedGitHubUrl("http://github.com/Comzvy/Paragrav"))
        assertFalse("spoofed host rejected", CoreUpdateManager.isAllowedGitHubUrl("https://evil-github.com/Comzvy/Paragrav"))
        assertFalse("empty rejected", CoreUpdateManager.isAllowedGitHubUrl(""))

        // 2. Version comparison
        assertTrue("2.43.0 > 2.42.0", CoreUpdateManager.compareVersions("2.43.0", "2.42.0") > 0)
        assertTrue("v2.42.1 > 2.42.0", CoreUpdateManager.compareVersions("v2.42.1", "2.42.0") > 0)
        assertEq("2.42.0 == v2.42.0", 0, CoreUpdateManager.compareVersions("2.42.0", "v2.42.0"))
        assertTrue("2.41.9 < 2.42.0", CoreUpdateManager.compareVersions("2.41.9", "2.42.0") < 0)

        // 2b. Slim initial-install vs normal update eligibility
        assertTrue(
            "slim missing core allows matching version",
            CoreUpdateManager.isCoreBundleInstallable("2.42.0", "2.42.0", requiresInitialCoreInstall = true),
        )
        assertTrue(
            "slim missing core allows older compatible bundle",
            CoreUpdateManager.isCoreBundleInstallable("2.42.0", "2.43.0", requiresInitialCoreInstall = true),
        )
        assertFalse(
            "installed core skips matching version",
            CoreUpdateManager.isCoreBundleInstallable("2.43.0", "2.43.0", requiresInitialCoreInstall = false),
        )
        assertTrue(
            "installed core offers newer version",
            CoreUpdateManager.isCoreBundleInstallable("2.44.0", "2.43.0", requiresInitialCoreInstall = false),
        )

        // 3. SHA256SUMS.txt parsing
        val sampleHash = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
        val sums = """
            deadbeefdeadbeefdeadbeefdeadbeefdeadbeefdeadbeefdeadbeefdeadbeef  Paragrav-v1.1.2-arm64.apk
            $sampleHash *dist/Paragrav-core-v2.43.0-arm64.tar.gz
        """.trimIndent()
        assertEq(
            "parse core bundle hash",
            sampleHash,
            CoreUpdateManager.parseSha256FromSums(sums, "Paragrav-core-v2.43.0-arm64.tar.gz"),
        )
        assertEq(
            "missing asset returns empty",
            "",
            CoreUpdateManager.parseSha256FromSums(sums, "nonexistent.tar.gz"),
        )

        // 4. Release JSON parsing
        val json = """
            [
              {
                "tag_name": "v1.1.2-rc1",
                "draft": false,
                "prerelease": true,
                "html_url": "https://github.com/Comzvy/Paragrav/releases/tag/v1.1.2-rc1",
                "published_at": "2026-12-21T10:00:00Z",
                "assets": [
                  {
                    "name": "Paragrav-core-v2.44.0-arm64.tar.gz",
                    "browser_download_url": "https://github.com/Comzvy/Paragrav/releases/download/v1.1.2-rc1/Paragrav-core-v2.44.0-arm64.tar.gz",
                    "size": 1234567,
                    "digest": "sha256:$sampleHash"
                  }
                ]
              },
              {
                "tag_name": "v1.1.2",
                "draft": false,
                "prerelease": false,
                "html_url": "https://github.com/Comzvy/Paragrav/releases/tag/v1.1.2",
                "published_at": "2026-12-21T09:00:00Z",
                "assets": [
                  {
                    "name": "Paragrav-core-v2.43.0-arm64.tar.gz",
                    "browser_download_url": "https://github.com/Comzvy/Paragrav/releases/download/v1.1.2/Paragrav-core-v2.43.0-arm64.tar.gz",
                    "size": 999999,
                    "digest": "sha256:$sampleHash"
                  },
                  {
                    "name": "SHA256SUMS.txt",
                    "browser_download_url": "https://github.com/Comzvy/Paragrav/releases/download/v1.1.2/SHA256SUMS.txt",
                    "size": 512
                  }
                ]
              }
            ]
        """.trimIndent()
        val stable = CoreUpdateManager.parseLatestCoreBundle(json, includePrereleases = false)
        assertTrue("stable bundle found", stable != null)
        assertEq("stable skips prerelease", "2.43.0", stable?.coreVersion)
        assertEq("stable extracts checksumsUrl", "https://github.com/Comzvy/Paragrav/releases/download/v1.1.2/SHA256SUMS.txt", stable?.checksumsUrl)
        val withPre = CoreUpdateManager.parseLatestCoreBundle(json, includePrereleases = true)
        assertEq("prerelease picked when enabled", "2.44.0", withPre?.coreVersion)

        // 5. Manifest reading & active core version resolution
        val tmpDir = Files.createTempDirectory("paragrav-core-update-test").toFile()
        try {
            assertEq("fallback when missing", RuntimeConfig.CORE_VERSION, CoreUpdateManager.resolveActiveCoreVersion(tmpDir))
            val runtimeDir = File(tmpDir, RuntimePaths.RUNTIME_ASSET).apply { mkdirs() }
            val manifestFile = File(runtimeDir, CoreUpdateManager.CORE_MANIFEST_FILE)
            manifestFile.writeText(
                """{"schemaVersion":1,"coreVersion":"99.0.0","appVersion":"99.0.0","minAppVersionCode":1,"arch":"arm64-v8a","files":{}}""",
            )
            assertEq("uses newer standalone coreVersion", "99.0.0", CoreUpdateManager.resolveActiveCoreVersion(tmpDir))
            val parsed = CoreUpdateManager.readManifestFile(manifestFile)
            assertTrue("manifest parsed", parsed != null)
            assertEq("manifest arch", "arm64-v8a", parsed?.arch)
            manifestFile.writeText("{invalid json")
            assertTrue("invalid manifest returns null", CoreUpdateManager.readManifestFile(manifestFile) == null)

            val bin = File(runtimeDir, "bin").apply { mkdirs() }
            File(bin, RuntimePaths.CORE_NAME).writeText("garbage")
            File(bin, RuntimePaths.LOADER_NAME).writeText("garbage")
            manifestFile.writeText(
                """{"schemaVersion":1,"coreVersion":"99.0.0","appVersion":"99.0.0","minAppVersionCode":1,"arch":"arm64-v8a","files":{}}""",
            )
            assertTrue(
                "garbage files without install marker are not a standalone core",
                !CoreUpdateManager.hasNewerStandaloneCore(tmpDir),
            )
            File(runtimeDir, RuntimePaths.RUNTIME_MARKER).writeText("x")
            File(File(tmpDir, RuntimePaths.WEB_ASSET).apply { mkdirs() }, "index.html").writeText("<html></html>")
            assertTrue(
                "complete newer standalone core is detected",
                CoreUpdateManager.hasNewerStandaloneCore(tmpDir),
            )
        } finally {
            tmpDir.deleteRecursively()
        }
        assertTrue("all assertions ran", passed >= 18)
    }
}

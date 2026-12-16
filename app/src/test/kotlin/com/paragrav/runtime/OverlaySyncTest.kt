package com.paragrav.runtime

import com.paragrav.install.EnvPaths
import org.junit.Test
import java.io.ByteArrayInputStream
import java.io.File
import java.io.FileInputStream
import java.io.IOException
import java.io.InputStream
import java.nio.charset.StandardCharsets
import java.nio.file.Files
import java.nio.file.LinkOption
import java.nio.file.Path
import java.nio.file.Paths
import java.util.Comparator
import java.util.Properties
import java.util.TreeSet
import java.util.concurrent.atomic.AtomicInteger

/**
 * Pure-JVM unit tests for [OverlaySync]:
 * atomic refresh of `$PREFIX/bin/agy-*` binaries on APK upgrade,
 * fast no-op on warm boot, preservation of live `etc/resolv.conf` and
 * `.installed` metadata, and self-healing on binary drift.
 */
class OverlaySyncTest {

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

    private fun createTempRoot(): Path {
        val candidates = arrayOf(
            System.getProperty("java.io.tmpdir"),
            System.getenv("TMPDIR"),
            System.getenv("PREFIX")?.let { "$it/tmp" },
            "/tmp"
        )
        for (c in candidates) {
            if (!c.isNullOrEmpty()) {
                val p = Paths.get(c)
                if (Files.isDirectory(p) && Files.isWritable(p)) {
                    return Files.createTempDirectory(p, "agy-overlay-sync-test-")
                }
            }
        }
        val fallback = Paths.get(System.getProperty("user.dir", "."), ".tmp-test")
        Files.createDirectories(fallback)
        return Files.createTempDirectory(fallback, "agy-overlay-sync-test-")
    }

    private fun deleteTree(root: Path?) {
        if (root == null || !Files.exists(root, LinkOption.NOFOLLOW_LINKS)) {
            return
        }
        Files.walk(root)
            .sorted(Comparator.reverseOrder())
            .forEach { p ->
                try {
                    Files.deleteIfExists(p)
                } catch (_: IOException) {
                }
            }
    }

    private class MapAssetSource : OverlaySync.AssetSource {
        private val files = LinkedHashMap<String, ByteArray>()
        val openCount = AtomicInteger(0)

        fun put(assetPath: String, content: String) {
            files[assetPath] = content.toByteArray(StandardCharsets.UTF_8)
        }

        override fun list(assetPath: String): Array<String> {
            val prefix = if (assetPath.endsWith("/")) assetPath else "$assetPath/"
            val children = TreeSet<String>()
            for (key in files.keys) {
                if (key.startsWith(prefix)) {
                    val rest = key.substring(prefix.length)
                    val slash = rest.indexOf('/')
                    children.add(if (slash >= 0) rest.substring(0, slash) else rest)
                }
            }
            return children.toTypedArray()
        }

        @Throws(IOException::class)
        override fun open(assetPath: String): InputStream {
            openCount.incrementAndGet()
            val data = files[assetPath] ?: throw IOException("missing fake asset: $assetPath")
            return ByteArrayInputStream(data)
        }
    }

    private fun testUpgradeRefreshWarmBootNoOpAndDriftHeal() {
        val root = createTempRoot()
        try {
            val prefix = root.resolve("usr").toFile()
            val binDir = File(prefix, "bin")
            val etcDir = File(prefix, "etc")
            assertTrue("mkdir bin", binDir.mkdirs())
            assertTrue("mkdir etc", etcDir.mkdirs())

            // Pre-upgrade state: stale agy-* binaries
            Files.write(File(binDir, "agy-daemon").toPath(), "old-daemon-v1".toByteArray(StandardCharsets.UTF_8))
            Files.write(File(binDir, "agy-fix-paths").toPath(), "old-fix-paths-v1".toByteArray(StandardCharsets.UTF_8))
            Files.write(File(binDir, "agy-notify").toPath(), "old-notify-v1".toByteArray(StandardCharsets.UTF_8))
            Files.write(File(binDir, "agy-upgrade").toPath(), "old-upgrade-v1".toByteArray(StandardCharsets.UTF_8))
            Files.write(File(etcDir, "resolv.conf").toPath(), "nameserver 8.8.4.4\n".toByteArray(StandardCharsets.UTF_8))

            val oldOverlaySha = "1111111111111111111111111111111111111111111111111111111111111111"
            val newOverlaySha = "2222222222222222222222222222222222222222222222222222222222222222"
            val pkgSha = "3333333333333333333333333333333333333333333333333333333333333333"

            Files.write(
                File(prefix, EnvPaths.MARKER).toPath(),
                "schema=2\noverlay_sha256=$oldOverlaySha\npkg_sha256=$pkgSha\n".toByteArray(StandardCharsets.UTF_8)
            )

            val assets = MapAssetSource()
            assets.put("env/overlay/bin/agy-daemon", "new-daemon-v2-binary-payload")
            assets.put("env/overlay/bin/agy-fix-paths", "new-fix-paths-v2-binary-payload")
            assets.put("env/overlay/bin/agy-notify", "new-notify-v2-binary-payload")
            assets.put("env/overlay/bin/agy-upgrade", "new-upgrade-v2-binary-payload-much-newer")
            assets.put("env/overlay/etc/profile.d/00-env.sh", "export PATH=\"\$PREFIX/bin:/system/bin\"\n")
            assets.put("env/overlay/etc/resolv.conf", "nameserver 1.1.1.1\n")

            // 1. Upgrade sync atomically replaces all stale binaries with 0755 permissions
            val r1 = OverlaySync.syncIfNeeded(prefix, newOverlaySha, 1000L, assets)
            assertTrue("upgrade reported changed", r1.changed)
            assertTrue("upgrade reported daemonUpdated", r1.daemonUpdated)
            assertEq("updated 5 files (skipping existing resolv.conf)", 5, r1.updatedFiles)

            assertEq(
                "agy-daemon refreshed",
                "new-daemon-v2-binary-payload",
                String(Files.readAllBytes(File(binDir, "agy-daemon").toPath()), StandardCharsets.UTF_8)
            )
            assertEq(
                "agy-upgrade refreshed",
                "new-upgrade-v2-binary-payload-much-newer",
                String(Files.readAllBytes(File(binDir, "agy-upgrade").toPath()), StandardCharsets.UTF_8)
            )
            assertTrue("agy-daemon executable", File(binDir, "agy-daemon").canExecute())
            assertTrue("agy-fix-paths executable", File(binDir, "agy-fix-paths").canExecute())
            assertTrue("agy-notify executable", File(binDir, "agy-notify").canExecute())
            assertTrue("agy-upgrade executable", File(binDir, "agy-upgrade").canExecute())

            // Live resolv.conf must NOT be clobbered
            assertEq(
                "existing resolv.conf preserved",
                "nameserver 8.8.4.4\n",
                String(Files.readAllBytes(File(etcDir, "resolv.conf").toPath()), StandardCharsets.UTF_8)
            )

            // .installed overlay_sha256 updated while pkg_sha256 preserved
            val installed = Properties()
            FileInputStream(File(prefix, EnvPaths.MARKER)).use { input -> installed.load(input) }
            assertEq(".installed overlay_sha256 updated", newOverlaySha, installed.getProperty("overlay_sha256"))
            assertEq(".installed pkg_sha256 preserved", pkgSha, installed.getProperty("pkg_sha256"))

            // No leftover temp files in bin/
            val binList = binDir.list()
            if (binList != null) {
                for (name in binList) {
                    assertFalse("no temp file left behind: $name", name.contains(".agy-tmp-"))
                }
            }

            // 2. Normal warm boot is a fast no-op (zero asset streams opened!)
            assets.openCount.set(0)
            val r2 = OverlaySync.syncIfNeeded(prefix, newOverlaySha, 1000L, assets)
            assertFalse("warm boot no-op changed=false", r2.changed)
            assertFalse("warm boot no-op daemonUpdated=false", r2.daemonUpdated)
            assertEq("warm boot opened zero assets", 0, assets.openCount.get())

            // 3. In-place APK reinstall (newer lastUpdateTime) re-verifies and skips identical files
            assets.put("env/overlay/bin/agy-upgrade", "new-upgrade-v3-hotfix")
            val r3 = OverlaySync.syncIfNeeded(prefix, newOverlaySha, 2000L, assets)
            assertTrue("in-place APK timestamp change refreshed drifted binary", r3.changed)
            assertFalse("unchanged daemon did not set daemonUpdated", r3.daemonUpdated)
            assertEq("only 1 changed binary rewritten", 1, r3.updatedFiles)
            assertEq(
                "agy-upgrade v3 landed",
                "new-upgrade-v3-hotfix",
                String(Files.readAllBytes(File(binDir, "agy-upgrade").toPath()), StandardCharsets.UTF_8)
            )

            // 4. Size drift / corruption on disk heals even with same manifest + APK timestamp
            Files.write(File(binDir, "agy-upgrade").toPath(), "truncated".toByteArray(StandardCharsets.UTF_8))
            val r4 = OverlaySync.syncIfNeeded(prefix, newOverlaySha, 2000L, assets)
            assertTrue("size drift healed automatically", r4.changed)
            assertEq(
                "agy-upgrade restored",
                "new-upgrade-v3-hotfix",
                String(Files.readAllBytes(File(binDir, "agy-upgrade").toPath()), StandardCharsets.UTF_8)
            )
        } finally {
            deleteTree(root)
        }
    }

    @Test
    fun runSuite() {
        passed = 0
        testUpgradeRefreshWarmBootNoOpAndDriftHeal()
        println("OverlaySyncTest: ALL $passed ASSERTIONS PASSED")
    }

    companion object {
        @JvmStatic
        fun main(args: Array<String>) {
            OverlaySyncTest().runSuite()
        }
    }
}

package com.paragrav.bridge

import org.junit.Test
import java.io.File
import java.nio.charset.StandardCharsets
import java.nio.file.Files
import java.nio.file.LinkOption
import java.nio.file.Path
import java.nio.file.Paths
import java.util.Comparator

/**
 * Dual-path pure-JVM + JUnit 4 unit tests for [AndroidBridge] local plugin UID validation,
 * canonical containment, and symlink-safe recursive deletion.
 */
class PluginPathSafetyTest {

    private var passed = 0

    private fun assertEq(label: String, expected: Any?, actual: Any?) {
        if (expected != actual) {
            throw AssertionError("$label: expected <$expected> but got <$actual>")
        }
        passed++
    }

    private fun assertNull(label: String, actual: Any?) {
        if (actual != null) {
            throw AssertionError("$label: expected null but got <$actual>")
        }
        passed++
    }

    private fun assertTrue(label: String, cond: Boolean) {
        if (!cond) throw AssertionError("$label: expected true")
        passed++
    }

    private fun assertFalse(label: String, cond: Boolean) {
        if (cond) throw AssertionError("$label: expected false")
        passed++
    }

    private fun testSanitizePluginUid() {
        val rejected = arrayOf(
            null,
            "",
            "   ",
            ".",
            "..",
            ".hidden",
            "..hidden",
            "../x",
            "..\\x",
            "a/../b",
            "a/b",
            "a\\b",
            "foo..bar",
            "bad\u0000uid",
            "space uid",
            "plugin:1",
        )
        for (bad in rejected) {
            assertNull("reject unsafe uid <$bad>", AndroidBridge.sanitizePluginUid(bad))
        }

        assertEq("accept kebab uid", "gemini-api-dev", AndroidBridge.sanitizePluginUid("gemini-api-dev"))
        assertEq("accept trimmed uid", "android_developer", AndroidBridge.sanitizePluginUid("  android_developer "))
        assertEq("accept internal single dot", "plugin.v1", AndroidBridge.sanitizePluginUid("plugin.v1"))
        assertEq("accept alphanumeric uid", "MyPlugin_123", AndroidBridge.sanitizePluginUid("MyPlugin_123"))
    }

    private fun resolveWritableTempBase(): Path {
        val candidates = arrayOf(
            System.getProperty("java.io.tmpdir"),
            System.getenv("TMPDIR"),
            System.getenv("PREFIX")?.let { "$it/tmp" },
            "/tmp",
        )
        for (c in candidates) {
            if (!c.isNullOrEmpty()) {
                val p = Paths.get(c)
                if (Files.isDirectory(p) && Files.isWritable(p)) {
                    return p
                }
            }
        }
        val fallback = Paths.get(System.getProperty("user.dir", "."), ".tmp-test")
        Files.createDirectories(fallback)
        return fallback
    }

    private fun testResolveSafePluginDirAndSymlinkDelete() {
        val tmpBase = resolveWritableTempBase()
        val tmpRoot = Files.createTempDirectory(tmpBase, "agy-plugin-safety-")
        try {
            val pluginsPath = tmpRoot.resolve("plugins")
            val outsidePath = tmpRoot.resolve("outside")
            Files.createDirectories(pluginsPath)
            Files.createDirectories(outsidePath)

            val outsideSentinel = outsidePath.resolve("important.txt")
            Files.write(outsideSentinel, "do-not-delete".toByteArray(StandardCharsets.UTF_8))

            val pluginsDir: File = pluginsPath.toFile()
            assertNull("resolve rejects '..'", AndroidBridge.resolveSafePluginDir(pluginsDir, ".."))
            assertNull("resolve rejects '.'", AndroidBridge.resolveSafePluginDir(pluginsDir, "."))
            assertNull("resolve rejects '.hidden'", AndroidBridge.resolveSafePluginDir(pluginsDir, ".hidden"))
            assertNull("resolve rejects '../x'", AndroidBridge.resolveSafePluginDir(pluginsDir, "../x"))

            val validDir = AndroidBridge.resolveSafePluginDir(pluginsDir, "gemini-api-dev")
            assertTrue("resolve accepts valid uid", validDir != null)
            assertEq("resolved dir name", "gemini-api-dev", validDir?.name)

            val topLevelEscape = pluginsPath.resolve("escape-plugin")
            val symlinksSupported = try {
                Files.createSymbolicLink(topLevelEscape, outsidePath)
                true
            } catch (_: UnsupportedOperationException) {
                false
            } catch (_: java.nio.file.FileSystemException) {
                false
            }

            if (symlinksSupported) {
                assertNull(
                    "resolve rejects symlink escaping pluginsDir",
                    AndroidBridge.resolveSafePluginDir(pluginsDir, "escape-plugin"),
                )
                assertTrue("outside sentinel untouched after rejected resolve", Files.exists(outsideSentinel))

                AndroidBridge.deleteRecursive(topLevelEscape.toFile())
                assertFalse("top-level symlink itself unlinked", Files.exists(topLevelEscape, LinkOption.NOFOLLOW_LINKS))
                assertTrue("outside directory preserved after deleting symlink", Files.isDirectory(outsidePath))
                assertTrue("outside sentinel preserved after deleting symlink", Files.exists(outsideSentinel))

                val pluginPath = pluginsPath.resolve("normal-plugin")
                Files.createDirectories(pluginPath)
                Files.write(
                    pluginPath.resolve("plugin.json"),
                    "{\"uid\":\"normal-plugin\"}".toByteArray(StandardCharsets.UTF_8),
                )
                val nestedSymlink = pluginPath.resolve("nested-link")
                Files.createSymbolicLink(nestedSymlink, outsidePath)
                val danglingSymlink = pluginPath.resolve("dangling-link")
                Files.createSymbolicLink(danglingSymlink, tmpRoot.resolve("does-not-exist-target"))

                AndroidBridge.deleteRecursive(pluginPath.toFile())

                assertFalse("plugin directory removed", Files.exists(pluginPath, LinkOption.NOFOLLOW_LINKS))
                assertFalse("nested symlink removed", Files.exists(nestedSymlink, LinkOption.NOFOLLOW_LINKS))
                assertFalse("dangling symlink removed", Files.exists(danglingSymlink, LinkOption.NOFOLLOW_LINKS))
                assertTrue("outside directory STILL intact after recursive delete", Files.isDirectory(outsidePath))
                assertTrue("outside sentinel STILL intact after recursive delete", Files.exists(outsideSentinel))
                assertEq(
                    "outside sentinel content unchanged",
                    "do-not-delete",
                    String(Files.readAllBytes(outsideSentinel), StandardCharsets.UTF_8),
                )
            }
        } finally {
            Files.walk(tmpRoot).use { stream ->
                stream.sorted(Comparator.reverseOrder()).forEach { p ->
                    try {
                        Files.deleteIfExists(p)
                    } catch (_: Exception) {
                    }
                }
            }
        }
    }

    @Test
    fun runSuite() {
        passed = 0
        testSanitizePluginUid()
        testResolveSafePluginDirAndSymlinkDelete()
        println("PluginPathSafetyTest: ALL $passed ASSERTIONS PASSED")
    }

    companion object {
        @JvmStatic
        fun main(args: Array<String>) {
            PluginPathSafetyTest().runSuite()
        }
    }
}

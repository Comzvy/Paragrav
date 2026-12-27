package com.paragrav.runtime

import com.paragrav.engine.opencode.OpenCodeInstallMigration
import com.paragrav.update.CoreUpdateManager
import org.junit.Test
import java.io.File
import java.io.IOException
import java.nio.charset.StandardCharsets
import java.nio.file.Files
import java.nio.file.LinkOption
import java.nio.file.StandardCopyOption

/**
 * Upgrade, interruption, rollback, OpenCode migration, web refresh, and
 * low-storage coverage for core install recovery.
 */
class CoreInstallRecoveryTest {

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
            throw AssertionError("$label: expected <$expected> but got <$actual>")
        }
        passed++
    }

    private fun tempRoot(): File = Files.createTempDirectory("paragrav-core-recovery").toFile()

    private fun write(file: File, text: String) {
        file.parentFile?.mkdirs()
        file.writeText(text, StandardCharsets.UTF_8)
    }

    private fun read(file: File): String = file.readText(StandardCharsets.UTF_8)

    private fun nioFs(): CoreInstaller.FsOps {
        return object : CoreInstaller.FsOps {
            override fun lstat(path: File): CoreInstaller.StatInfo {
                val p = path.toPath()
                if (!Files.exists(p, LinkOption.NOFOLLOW_LINKS)) {
                    return CoreInstaller.StatInfo(CoreInstaller.EntryKind.MISSING, 0)
                }
                if (Files.isSymbolicLink(p)) {
                    return CoreInstaller.StatInfo(CoreInstaller.EntryKind.SYMLINK, 0x1FF)
                }
                if (Files.isDirectory(p, LinkOption.NOFOLLOW_LINKS)) {
                    return CoreInstaller.StatInfo(CoreInstaller.EntryKind.DIRECTORY, 0x1ED)
                }
                return CoreInstaller.StatInfo(CoreInstaller.EntryKind.FILE, 0x1A4)
            }

            override fun ensureOwnerRwx(dir: File, currentMode: Int) {
                dir.setReadable(true, true)
                dir.setWritable(true, true)
                dir.setExecutable(true, true)
            }

            override fun list(dir: File): Array<String>? = dir.list()

            override fun remove(path: File) {
                Files.deleteIfExists(path.toPath())
            }

            override fun rename(from: File, to: File): Boolean {
                return try {
                    Files.move(from.toPath(), to.toPath(), StandardCopyOption.ATOMIC_MOVE)
                    true
                } catch (_: IOException) {
                    from.renameTo(to)
                }
            }

            override fun mkdirs(dir: File) {
                if (!dir.isDirectory && !dir.mkdirs() && !dir.isDirectory) {
                    throw IOException("cannot create $dir")
                }
            }
        }
    }

    /** Layout matching a current release install: core under runtime/, OpenCode nested inside it. */
    private fun seedReleaseLayout(filesDir: File, coreLabel: String, openCodeLabel: String) {
        write(File(filesDir, "runtime/bin/${RuntimePaths.CORE_NAME}"), coreLabel)
        write(File(filesDir, "runtime/bin/${RuntimePaths.LOADER_NAME}"), "loader")
        write(File(filesDir, "runtime/${RuntimePaths.RUNTIME_MARKER}"), "bundled-hash")
        write(File(filesDir, "runtime/opencode/opencode"), openCodeLabel)
        write(File(filesDir, "runtime/opencode/opencode-pty"), "pty-$openCodeLabel")
        write(File(filesDir, "web/index.html"), "<html>old</html>")
        write(File(filesDir, "web/${RuntimePaths.WEB_MARKER}"), "1")
        write(File(filesDir, "web/generated/main.js"), "old-main")
    }

    private fun testUpgradeFromReleaseLayoutKeepsOpenCode() {
        val filesDir = tempRoot()
        try {
            seedReleaseLayout(filesDir, "core-v1", "imported-opencode")
            CoreInstallRecovery.recoverOnStartup(filesDir)
            val migrated = File(filesDir, "opencode/opencode")
            assertTrue("migrated OpenCode binary exists", migrated.isFile)
            assertEq("imported binary preserved", "imported-opencode", read(migrated))
            assertEq("pty preserved", "pty-imported-opencode", read(File(filesDir, "opencode/opencode-pty")))

            val runtimeDir = File(filesDir, "runtime")
            CoreInstaller.replaceRuntimeDir(filesDir, runtimeDir, object : CoreInstaller.StageInstaller {
                override fun populateStage(stageDir: File) {
                    write(File(stageDir, "bin/${RuntimePaths.CORE_NAME}"), "core-v2")
                    write(File(stageDir, "bin/${RuntimePaths.LOADER_NAME}"), "loader")
                }
            }, nioFs())

            assertEq("new core swapped in", "core-v2", read(File(runtimeDir, "bin/${RuntimePaths.CORE_NAME}")))
            assertTrue("OpenCode survived runtime replacement", File(filesDir, "opencode/opencode").isFile)
            assertEq("OpenCode contents unchanged", "imported-opencode", read(File(filesDir, "opencode/opencode")))
            assertTrue("previous runtime kept until ready", CoreInstallRecovery.readTrial(filesDir) != null)
        } finally {
            filesDir.deleteRecursively()
            CoreInstallRecovery.resetProcessFlagsForTest()
        }
    }

    private fun testMigrationNeverLosesPartialOrImportedInstall() {
        val filesDir = tempRoot()
        try {
            write(File(filesDir, "runtime/opencode/opencode"), "legacy")
            write(File(filesDir, "opencode/opencode"), "already-migrated")
            assertTrue("migrate with both copies", OpenCodeInstallMigration.migrate(filesDir))
            assertEq("destination wins when already present", "already-migrated", read(File(filesDir, "opencode/opencode")))
            assertTrue("legacy copy left until destination is confirmed", File(filesDir, "runtime/opencode/opencode").isFile)

            val rewritten = OpenCodeInstallMigration.rewriteLegacyPath(
                File(filesDir, "runtime/opencode/opencode").absolutePath,
                filesDir,
            )
            assertEq(
                "prefs path rewritten off runtime/",
                File(filesDir, "opencode/opencode").absolutePath,
                rewritten,
            )
        } finally {
            filesDir.deleteRecursively()
        }
    }

    private fun testInterruptedSwapRestoresPreviousRuntime() {
        val filesDir = tempRoot()
        try {
            seedReleaseLayout(filesDir, "good-core", "oc")
            val live = File(filesDir, "runtime")
            val backup = File(filesDir, CoreInstaller.RUNTIME_OLD_PREFIX + "crash")
            assertTrue("evict live runtime", live.renameTo(backup))
            assertFalse("runtime missing after interrupted swap", live.exists())
            write(File(filesDir, CoreInstaller.RUNTIME_STAGE_PREFIX + "partial/bin/x"), "junk")
            write(File(filesDir, CoreInstallRecovery.CORE_STAGE_PREFIX + "partial/core-manifest.json"), "{}")

            CoreInstallRecovery.recoverOnStartup(filesDir)

            assertTrue("runtime restored from backup", File(filesDir, "runtime/bin/${RuntimePaths.CORE_NAME}").isFile)
            assertEq("restored core contents", "good-core", read(File(filesDir, "runtime/bin/${RuntimePaths.CORE_NAME}")))
            assertFalse("stage leftover removed", File(filesDir, CoreInstaller.RUNTIME_STAGE_PREFIX + "partial").exists())
            assertFalse("core-stage leftover removed", File(filesDir, CoreInstallRecovery.CORE_STAGE_PREFIX + "partial").exists())
            assertTrue("OpenCode migrated from restored runtime", File(filesDir, "opencode/opencode").isFile)
        } finally {
            filesDir.deleteRecursively()
            CoreInstallRecovery.resetProcessFlagsForTest()
        }
    }

    private fun testInterruptionAfterEachSwapStep() {
        val filesDir = tempRoot()
        try {
            seedReleaseLayout(filesDir, "old-core", "oc")
            OpenCodeInstallMigration.migrate(filesDir)

            // Step: stage populated, live still in place
            write(File(filesDir, ".runtime-stage-s1/bin/${RuntimePaths.CORE_NAME}"), "new-core")
            CoreInstallRecovery.recoverOnStartup(filesDir)
            assertEq("live core untouched while only stage exists", "old-core", read(File(filesDir, "runtime/bin/${RuntimePaths.CORE_NAME}")))
            assertFalse("orphan stage removed", File(filesDir, ".runtime-stage-s1").exists())

            // Step: live renamed aside, stage not yet promoted
            val live = File(filesDir, "runtime")
            val old = File(filesDir, CoreInstaller.RUNTIME_OLD_PREFIX + "s2")
            assertTrue("rename live to old", live.renameTo(old))
            write(File(filesDir, ".runtime-stage-s2/bin/${RuntimePaths.CORE_NAME}"), "new-core")
            CoreInstallRecovery.recoverOnStartup(filesDir)
            assertEq("previous runtime restored", "old-core", read(File(filesDir, "runtime/bin/${RuntimePaths.CORE_NAME}")))

            // Step: new runtime in place, old kept, web swap interrupted
            write(File(filesDir, "runtime/bin/${RuntimePaths.CORE_NAME}"), "new-core")
            val web = File(filesDir, "web")
            val webOld = File(filesDir, CoreInstallRecovery.WEB_OLD_PREFIX + "s3")
            assertTrue("rename web aside", web.renameTo(webOld))
            CoreInstallRecovery.recoverOnStartup(filesDir)
            assertTrue("web restored", File(filesDir, "web/index.html").isFile)
            assertTrue("OpenCode still present", File(filesDir, "opencode/opencode").isFile)
        } finally {
            filesDir.deleteRecursively()
            CoreInstallRecovery.resetProcessFlagsForTest()
        }
    }

    private fun testRollbackAfterRepeatedFailedStarts() {
        val filesDir = tempRoot()
        try {
            seedReleaseLayout(filesDir, "good-core", "oc")
            OpenCodeInstallMigration.migrate(filesDir)
            val runtimeDir = File(filesDir, "runtime")
            CoreInstaller.replaceRuntimeDir(filesDir, runtimeDir, object : CoreInstaller.StageInstaller {
                override fun populateStage(stageDir: File) {
                    write(File(stageDir, "bin/${RuntimePaths.CORE_NAME}"), "bad-core")
                    write(File(stageDir, "bin/${RuntimePaths.LOADER_NAME}"), "loader")
                }
            }, nioFs())
            assertEq("trial core installed", "bad-core", read(File(runtimeDir, "bin/${RuntimePaths.CORE_NAME}")))

            CoreInstallRecovery.noteLaunchAttempt(filesDir)
            CoreInstallRecovery.markStartFailed(filesDir)
            CoreInstallRecovery.prepareRetry()
            CoreInstallRecovery.noteLaunchAttempt(filesDir)
            assertEq("still on trial after first failure", "bad-core", read(File(runtimeDir, "bin/${RuntimePaths.CORE_NAME}")))

            CoreInstallRecovery.prepareRetry()
            CoreInstallRecovery.noteLaunchAttempt(filesDir)
            assertEq("rolled back after repeated failures", "good-core", read(File(runtimeDir, "bin/${RuntimePaths.CORE_NAME}")))
            assertTrue("OpenCode survived rollback", File(filesDir, "opencode/opencode").isFile)
        } finally {
            filesDir.deleteRecursively()
            CoreInstallRecovery.resetProcessFlagsForTest()
        }
    }

    private fun testRetryDropsBrokenStandaloneCore() {
        val filesDir = tempRoot()
        try {
            write(File(filesDir, "runtime/bin/${RuntimePaths.CORE_NAME}"), "garbage")
            write(File(filesDir, "runtime/bin/${RuntimePaths.LOADER_NAME}"), "garbage")
            write(
                File(filesDir, "runtime/${CoreUpdateManager.CORE_MANIFEST_FILE}"),
                """{"schemaVersion":1,"coreVersion":"99.0.0","appVersion":"99.0.0","minAppVersionCode":1,"arch":"arm64-v8a","files":{}}""",
            )
            write(File(filesDir, "web/index.html"), "<html></html>")
            assertFalse(
                "garbage standalone without marker is not treated as installed",
                CoreUpdateManager.hasNewerStandaloneCore(filesDir),
            )

            write(File(filesDir, "runtime/${RuntimePaths.RUNTIME_MARKER}"), "x")
            write(File(filesDir, "runtime/opencode/opencode"), "keep-me")
            assertTrue("usable newer standalone detected", CoreUpdateManager.hasNewerStandaloneCore(filesDir))

            CoreInstallRecovery.markStartFailed(filesDir)
            assertTrue(
                "retry reports recovery",
                CoreInstallRecovery.recoverFromRetry(filesDir, bundledAvailable = true),
            )
            assertFalse("broken standalone runtime discarded", File(filesDir, "runtime").exists())
            assertTrue("OpenCode kept after discarding standalone", File(filesDir, "opencode/opencode").isFile)
            assertEq("imported OpenCode preserved", "keep-me", read(File(filesDir, "opencode/opencode")))
        } finally {
            filesDir.deleteRecursively()
            CoreInstallRecovery.resetProcessFlagsForTest()
        }
    }

    private fun testPendingUpdateAppliesAtRestartAndKeepsPrevious() {
        val filesDir = tempRoot()
        try {
            seedReleaseLayout(filesDir, "running-core", "oc")
            OpenCodeInstallMigration.migrate(filesDir)
            val pending = File(filesDir, CoreInstallRecovery.PENDING_DIR_NAME)
            write(File(pending, "runtime/bin/${RuntimePaths.CORE_NAME}"), "pending-core")
            write(File(pending, "runtime/bin/${RuntimePaths.LOADER_NAME}"), "loader")
            write(File(pending, "web/index.html"), "<html>new</html>")
            write(File(filesDir, CoreInstallRecovery.PENDING_READY_FILE), "9.9.9")

            assertTrue("pending update detected", CoreInstallRecovery.hasPendingUpdate(filesDir))
            assertEq("live core unchanged while staged", "running-core", read(File(filesDir, "runtime/bin/${RuntimePaths.CORE_NAME}")))

            assertTrue("apply pending", CoreInstallRecovery.applyPendingUpdate(filesDir))
            assertEq("pending core now live", "pending-core", read(File(filesDir, "runtime/bin/${RuntimePaths.CORE_NAME}")))
            assertTrue("previous kept until ready", CoreInstallRecovery.readTrial(filesDir) != null)
            assertTrue("OpenCode survived pending apply", File(filesDir, "opencode/opencode").isFile)
            CoreInstallRecovery.confirmReady(filesDir)
            assertTrue("trial cleared after ready", CoreInstallRecovery.readTrial(filesDir) == null)
        } finally {
            filesDir.deleteRecursively()
            CoreInstallRecovery.resetProcessFlagsForTest()
        }
    }

    private fun testLowStorageLeavesGoodCopy() {
        val filesDir = tempRoot()
        try {
            seedReleaseLayout(filesDir, "good-core", "oc")
            CoreInstallRecovery.spaceProbe = CoreInstallRecovery.SpaceProbe { 1024L }
            var threw = false
            try {
                CoreInstallRecovery.ensureFreeSpace(filesDir, CoreInstallRecovery.requiredFreeBytes(filesDir))
            } catch (e: IOException) {
                threw = e.message?.contains("Not enough storage") == true
            }
            assertTrue("low storage rejected", threw)
            assertEq("good core untouched", "good-core", read(File(filesDir, "runtime/bin/${RuntimePaths.CORE_NAME}")))

            val pending = File(filesDir, CoreInstallRecovery.PENDING_DIR_NAME)
            write(File(pending, "runtime/bin/${RuntimePaths.CORE_NAME}"), "pending-core")
            write(File(pending, "web/index.html"), "<html>new</html>")
            write(File(filesDir, CoreInstallRecovery.PENDING_READY_FILE), "9.9.9")
            var applyThrew = false
            try {
                CoreInstallRecovery.applyPendingUpdate(filesDir)
            } catch (_: IOException) {
                applyThrew = true
            }
            assertTrue("pending apply refused on low storage", applyThrew)
            assertEq("live core still good after refused apply", "good-core", read(File(filesDir, "runtime/bin/${RuntimePaths.CORE_NAME}")))
            assertTrue("pending kept for a later retry", CoreInstallRecovery.hasPendingUpdate(filesDir))
        } finally {
            CoreInstallRecovery.resetProcessFlagsForTest()
            filesDir.deleteRecursively()
        }
    }

    private fun testAppOwnedWebRefreshAfterApkUpdate() {
        val filesDir = tempRoot()
        try {
            val web = File(filesDir, "web")
            write(File(web, "index.html"), "old-index")
            write(File(web, "generated/main.js"), "old-main")
            write(File(web, "core-only.txt"), "from-standalone")
            write(File(web, RuntimePaths.WEB_MARKER), "2.99.0")
            assertTrue(
                "missing bridge marker requests refresh",
                CoreInstallRecovery.shouldRefreshAppOwnedWeb(web, apkUpdated = false, expectedBridgeVersion = 1),
            )
            val apkWeb = File(filesDir, "apk-web")
            write(File(apkWeb, "index.html"), "new-index")
            write(File(apkWeb, "generated/main.js"), "new-main")
            CoreInstallRecovery.overlayTree(apkWeb, web)
            CoreInstallRecovery.writeWebBridgeMarker(web, 1, 46)
            assertEq("index refreshed", "new-index", read(File(web, "index.html")))
            assertEq("generated bundle refreshed", "new-main", read(File(web, "generated/main.js")))
            assertEq("standalone-only file kept", "from-standalone", read(File(web, "core-only.txt")))
            assertFalse(
                "refresh complete",
                CoreInstallRecovery.shouldRefreshAppOwnedWeb(web, apkUpdated = false, expectedBridgeVersion = 1),
            )
            assertTrue(
                "apk update forces refresh",
                CoreInstallRecovery.shouldRefreshAppOwnedWeb(web, apkUpdated = true, expectedBridgeVersion = 1),
            )
        } finally {
            filesDir.deleteRecursively()
        }
    }

    @Test
    fun runSuite() {
        passed = 0
        CoreInstallRecovery.resetProcessFlagsForTest()
        testUpgradeFromReleaseLayoutKeepsOpenCode()
        testMigrationNeverLosesPartialOrImportedInstall()
        testInterruptedSwapRestoresPreviousRuntime()
        testInterruptionAfterEachSwapStep()
        testRollbackAfterRepeatedFailedStarts()
        testRetryDropsBrokenStandaloneCore()
        testPendingUpdateAppliesAtRestartAndKeepsPrevious()
        testLowStorageLeavesGoodCopy()
        testAppOwnedWebRefreshAfterApkUpdate()
        println("CoreInstallRecoveryTest: $passed assertions passed.")
    }
}

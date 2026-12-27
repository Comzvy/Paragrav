package com.paragrav.ui.startup

import com.paragrav.core.CoreRuntimeState
import com.paragrav.ui.NativeCopy
import com.paragrav.ui.storage.StorageAccessPolicy
import org.junit.Test
import java.io.File
import java.nio.file.Files
import java.util.Locale

/**
 * Regression tests for All files access explanation/postpone/return handling
 * and splash preparation progress / stall timeout.
 */
class StartupUxPolicyTest {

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

    private fun testStoragePolicy() {
        assertEq(
            "first launch without grant shows explanation",
            StorageAccessPolicy.StartupAction.SHOW_EXPLANATION,
            StorageAccessPolicy.startupAction(granted = false, postponed = false),
        )
        assertEq(
            "granted starts core",
            StorageAccessPolicy.StartupAction.START_CORE,
            StorageAccessPolicy.startupAction(granted = true, postponed = false),
        )
        assertEq(
            "postponed starts core without Settings",
            StorageAccessPolicy.StartupAction.START_CORE,
            StorageAccessPolicy.startupAction(granted = false, postponed = true),
        )
        assertFalse(
            "Settings never opens before explanation",
            StorageAccessPolicy.shouldOpenSettingsImmediately(),
        )
        assertEq(
            "return without leaving keeps waiting",
            StorageAccessPolicy.ReturnAction.KEEP_WAITING,
            StorageAccessPolicy.onSettingsReturn(
                granted = false,
                sawStopWhileAwaiting = false,
                currentlyAwaiting = true,
            ),
        )
        assertEq(
            "return granted starts core",
            StorageAccessPolicy.ReturnAction.START_CORE,
            StorageAccessPolicy.onSettingsReturn(
                granted = true,
                sawStopWhileAwaiting = true,
                currentlyAwaiting = true,
            ),
        )
        assertEq(
            "return refused shows refusal screen",
            StorageAccessPolicy.ReturnAction.SHOW_REFUSAL,
            StorageAccessPolicy.onSettingsReturn(
                granted = false,
                sawStopWhileAwaiting = true,
                currentlyAwaiting = true,
            ),
        )
        assertEq(
            "runtime denial shows refusal",
            StorageAccessPolicy.ReturnAction.SHOW_REFUSAL,
            StorageAccessPolicy.onRuntimePermissionResult(false),
        )
        assertTrue("later persists postpone", StorageAccessPolicy.persistPostponeOnLater())
        assertTrue("refusal continue persists postpone", StorageAccessPolicy.persistPostponeOnRefusalContinue())
    }

    private fun testCopyTables() {
        assertEq("Indonesian locale id", NativeCopy.LANG_ID, NativeCopy.languageOf(Locale("id")))
        assertEq("legacy Indonesian locale in", NativeCopy.LANG_ID, NativeCopy.languageOf(Locale("in")))
        assertEq("English fallback", NativeCopy.LANG_EN, NativeCopy.languageOf(Locale.US))
        assertEq("EN and ID keys match", NativeCopy.EN.keys, NativeCopy.ID.keys)
        for (key in NativeCopy.keys()) {
            assertTrue("EN $key non-empty", NativeCopy.text(NativeCopy.LANG_EN, key).isNotEmpty())
            assertTrue("ID $key non-empty", NativeCopy.text(NativeCopy.LANG_ID, key).isNotEmpty())
            assertTrue(
                "ID $key is translated",
                NativeCopy.text(NativeCopy.LANG_EN, key) != NativeCopy.text(NativeCopy.LANG_ID, key),
            )
        }
        val enBody = NativeCopy.text(NativeCopy.LANG_EN, "storage_body")
        val idBody = NativeCopy.text(NativeCopy.LANG_ID, "storage_body")
        val enWithout = NativeCopy.text(NativeCopy.LANG_EN, "storage_without")
        val idWithout = NativeCopy.text(NativeCopy.LANG_ID, "storage_without")
        assertTrue("EN body leads with shared-folder projects", enBody.startsWith("Paragrav needs All files access to open and edit projects"))
        assertTrue("ID body leads with shared-folder projects", idBody.startsWith("Paragrav memerlukan Akses semua file untuk membuka dan mengedit proyek"))
        assertTrue("EN without-access line mentions projects", enWithout.contains("projects"))
        assertTrue("ID without-access line mentions projects", idWithout.contains("proyek"))
        val presented = SplashErrorCopy.present(NativeCopy.LANG_EN, "core did not start within 60s")
        assertEq("plain timeout title", "Paragrav could not start", presented.title)
        assertEq("plain timeout body", "Try again, or restart the phone.", presented.body)
        assertTrue("timeout detail kept", presented.technicalDetail.contains("60s"))
        assertFalse("plain body hides raw timeout", presented.body.contains("60s"))
        val idPresented = SplashErrorCopy.present(NativeCopy.LANG_ID, "core did not start within 60s")
        assertEq("ID timeout title", "Paragrav belum bisa dimulai", idPresented.title)
    }

    private fun testTimeoutPolicy() {
        val start = 1_000L
        var state = SplashTimeoutPolicy.initial(start)
        val idle = StartupProgress.Snapshot(
            phase = StartupProgress.Phase.IDLE,
            advancing = false,
            filesWritten = 0,
            bytesWritten = 0L,
            percent = 0,
            fingerprint = "idle",
            technicalDetail = null,
        )
        state = SplashTimeoutPolicy.onProgress(state, start, idle)
        assertFalse(
            "no fatal at 10s while still within stall window",
            SplashTimeoutPolicy.shouldShowFatal(state, start + 10_000L, idle),
        )
        val extracting = idle.copy(
            phase = StartupProgress.Phase.EXTRACTING_RUNTIME,
            advancing = true,
            filesWritten = 12,
            bytesWritten = 4096L,
            fingerprint = "stage:12:4096",
        )
        state = SplashTimeoutPolicy.onProgress(state, start + 50_000L, extracting)
        assertFalse(
            "advancing install does not time out at 70s",
            SplashTimeoutPolicy.shouldShowFatal(state, start + 70_000L, extracting),
        )
        val stalled = extracting.copy(advancing = false)
        assertTrue(
            "stall after 60s without progress is fatal",
            SplashTimeoutPolicy.shouldShowFatal(state, start + 50_000L + 60_000L, stalled),
        )
        assertFalse(
            "preparing copy hidden before 3s",
            SplashTimeoutPolicy.showPreparingCopy(SplashTimeoutPolicy.initial(start), start + 2_000L),
        )
        assertTrue(
            "preparing copy after 3s",
            SplashTimeoutPolicy.showPreparingCopy(SplashTimeoutPolicy.initial(start), start + 3_000L),
        )
        assertTrue(
            "longer copy after 15s",
            SplashTimeoutPolicy.showLongerThanUsual(SplashTimeoutPolicy.initial(start), start + 15_000L),
        )
    }

    private fun testFilesystemProgress() {
        CoreRuntimeState.lastError = null
        CoreRuntimeState.restarting = false
        CoreRuntimeState.serverUrl = null
        CoreRuntimeState.activeLaunchGeneration = 0
        val root = Files.createTempDirectory("agy-startup-progress").toFile()
        try {
            val progress = FilesystemStartupProgress(root, coreUpdateJson = null, minScanIntervalMs = 0L)
            val idle = progress.snapshot()
            assertEq("empty files dir is idle", StartupProgress.Phase.IDLE, idle.phase)

            val stage = File(root, ".runtime-stage-test")
            assertTrue("stage dir created", stage.mkdirs())
            File(stage, "bin").mkdirs()
            File(stage, "bin/tool").writeText("abc")
            val extracting = progress.snapshot()
            assertEq(
                "stage dir reports runtime extract",
                StartupProgress.Phase.EXTRACTING_RUNTIME,
                extracting.phase,
            )
            assertTrue("stage extract counts files", extracting.filesWritten >= 1)
            assertTrue("stage extract reports advancing", extracting.advancing)

            File(stage, "bin/tool2").writeText("abcdef")
            val more = progress.snapshot()
            assertTrue("more files still advancing", more.advancing)
            assertTrue("file count grew", more.filesWritten > extracting.filesWritten)
        } finally {
            root.deleteRecursively()
            CoreRuntimeState.lastError = null
            CoreRuntimeState.serverUrl = null
            CoreRuntimeState.activeLaunchGeneration = 0
            CoreRuntimeState.restarting = false
        }
    }

    @Test
    fun runSuite() {
        passed = 0
        testStoragePolicy()
        testCopyTables()
        testTimeoutPolicy()
        testFilesystemProgress()
        println("StartupUxPolicyTest: ALL $passed ASSERTIONS PASSED")
    }

    companion object {
        @JvmStatic
        fun main(args: Array<String>) {
            StartupUxPolicyTest().runSuite()
        }
    }
}
